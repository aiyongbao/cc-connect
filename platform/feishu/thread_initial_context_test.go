package feishu

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenhg5/cc-connect/core"
	lark "github.com/larksuite/oapi-sdk-go/v3"
)

// Only an automatically bootstrapped topic root is optional on resume. An
// explicit quote of a different message or a non-isolated quote stays normal
// context so the fix cannot silently discard the user's chosen reference.
func TestDispatchMessage_OnlyThreadRootBecomesInitialContext(t *testing.T) {
	for _, tc := range []struct {
		name        string
		isolated    bool
		parent      string
		text        string
		wantInitial bool
		withStaged  bool
	}{
		{name: "root bootstrap", isolated: true, parent: "om_root", text: "retry", wantInitial: true},
		{name: "bare mention with root and staged attachment", isolated: true, parent: "om_root", wantInitial: true, withStaged: true},
		{name: "explicit child quote", isolated: true, parent: "om_child", text: "retry"},
		{name: "non-isolated quote", parent: "om_root", text: "retry"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal":
					writeJSON(t, w, map[string]any{"code": 0, "tenant_access_token": "test-token", "expire": 7200})
				case r.URL.Path == "/open-apis/im/v1/messages/"+tc.parent:
					writeJSON(t, w, map[string]any{"code": 0, "data": map[string]any{"items": []map[string]any{{
						"msg_type": "text", "parent_id": "",
						"sender": map[string]any{"id": "user", "sender_type": "user"},
						"body":   map[string]any{"content": `{"text":"quoted reference"}`},
					}}}})
				case r.URL.Path == "/open-apis/im/v1/messages/om_staged/resources/file_staged":
					w.Header().Set("Content-Type", "application/octet-stream")
					_, _ = w.Write([]byte("new attachment"))
				default:
					writeJSON(t, w, map[string]any{"code": 0})
				}
			}))
			defer srv.Close()
			var got *core.Message
			p := &Platform{
				platformName: "feishu", domain: srv.URL, appID: "app", appSecret: "test-secret", botOpenID: "bot",
				threadIsolation:      tc.isolated,
				client:               lark.NewClient("app", "test-secret", lark.WithOpenBaseUrl(srv.URL), lark.WithHttpClient(srv.Client())),
				handler:              func(_ core.Platform, msg *core.Message) { got = msg },
				resourceDownloadHTTP: srv.Client(), resourceChunkSize: 1 << 20, resourceMaxBytes: defaultResourceMaxBytes,
				fetchResourceToken: func(context.Context) (string, error) { return "test-token", nil },
			}
			const key = "feishu:oc_chat:root:om_root"
			rctx := replyContext{messageID: "om_retry", chatID: "oc_chat", sessionKey: key, bootstrapThread: true}
			var staged []stagedAttachment
			if tc.withStaged {
				staged = []stagedAttachment{{messageID: "om_staged", msgType: "file", content: `{"file_key":"file_staged","file_name":"new.txt"}`}}
			}
			p.dispatchMessageWithHistory(context.Background(), "text", `{"text":"`+tc.text+`"}`, nil, "om_retry", key, "user", "oc_chat", rctx, tc.parent, 0, groupHistoryContext{}, staged)
			if got == nil || got.Content != tc.text {
				t.Fatalf("current user message lost: %+v", got)
			}
			if tc.wantInitial {
				if got.InitialContext == nil || !strings.Contains(got.InitialContext.Text, "quoted reference") || got.ExtraContent != "" {
					t.Fatalf("root must be optional initial context: %+v", got)
				}
			} else if got.InitialContext != nil || !strings.Contains(got.ExtraContent, "quoted reference") {
				t.Fatalf("normal quote must survive resume: %+v", got)
			}
			if tc.withStaged && (len(got.InitialContext.Files) != 0 || len(got.Files) != 1 || got.Files[0].FileName != "new.txt" || string(got.Files[0].Data) != "new attachment") {
				t.Fatalf("released attachment must travel with the current message, not the optional root: %+v", got)
			}
		})
	}
}

package ctrl

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"git.xswitch.cn/xswitch/proto/go/proto/xctrl"
	"git.xswitch.cn/xswitch/proto/xctrl/client"
	"git.xswitch.cn/xswitch/proto/xctrl/errors"
	"git.xswitch.cn/xswitch/proto/xctrl/metadata"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Request RPC 请求对象
type Request struct {
	Version string           `json:"jsonrpc"`
	Method  string           `json:"method"`
	ID      *json.RawMessage `json:"id"`
	Params  *json.RawMessage `json:"params"`
}

// Request RPC 请求对象
type XRequest struct {
	Version string      `json:"jsonrpc"`
	Method  string      `json:"method"`
	ID      interface{} `json:"id"`
	Params  interface{} `json:"params"`
}

// Response RPC 返回对象
type Response struct {
	Version string           `json:"jsonrpc"`
	ID      *json.RawMessage `json:"id"`
	Result  interface{}      `json:"result,omitempty"`
	Error   interface{}      `json:"error,omitempty"`
}

// Result RPC 异步返回对象
type Result struct {
	Version string           `json:"jsonrpc"`
	ID      *json.RawMessage `json:"id"`
	Result  *json.RawMessage `json:"result,omitempty"`
	Error   *json.RawMessage `json:"error,omitempty"`
}

// Message Node异步请求消息
type Message struct {
	Version string           `json:"jsonrpc"`
	Method  string           `json:"method"`
	ID      *json.RawMessage `json:"id"`
	Params  *json.RawMessage `json:"params"`
	Result  *json.RawMessage `json:"result,omitempty"`
	Error   *json.RawMessage `json:"error,omitempty"`
}

func (m *Message) String() string {
	b, _ := json.Marshal(m)
	return string(b)
}

func (r *Response) getError(method string) error {
	if r.Error == nil {
		return nil
	}
	// Keep the v1.2 SDK's 500 code and include the remote RPC code in the detail.
	fields, _ := r.Error.(map[string]interface{})
	if text, ok := r.Error.(string); ok {
		if !strings.HasPrefix(strings.TrimSpace(text), "{") || json.Unmarshal([]byte(text), &fields) != nil {
			fields = map[string]interface{}{"message": text}
		}
	}
	if code, ok := fields["code"].(float64); ok && code != 500 {
		method = fmt.Sprintf("%s (RPC code %v)", method, code)
	}
	return errors.InternalServerError("nats.jsonrpc.client", "%s", serverErrorMessage(method, fields, true))
}

const internalServerError = "Internal Server Error"

func genericServerError(s string) bool {
	s = strings.TrimSpace(s)
	return s == "" || strings.EqualFold(s, internalServerError)
}

// Generated responses may discard diagnostic fields. Only decode the original
// result again for timeouts and generic 500s.
func enrichErrorResponse(req client.Request, opts client.CallOptions, started time.Time, resp interface{}, body []byte) {
	var code int32
	var message string
	var setMessage func(string)
	switch r := resp.(type) {
	case *xctrl.XNativeJSResponse:
		if r == nil {
			return
		}
		code, message = r.Code, r.Message
		setMessage = func(text string) { r.Message = text }
	case interface {
		protoreflect.ProtoMessage
		GetCode() int32
		GetMessage() string
	}:
		code, message = r.GetCode(), r.GetMessage()
		setMessage = func(text string) {
			m := r.ProtoReflect()
			field := m.Descriptor().Fields().ByName("message")
			if field != nil && field.Kind() == protoreflect.StringKind && !field.IsList() {
				m.Set(field, protoreflect.ValueOfString(text))
			}
		}
	default:
		return
	}
	if code != 408 && (code != 500 || !genericServerError(message)) {
		return
	}

	var rpc struct {
		Result map[string]interface{} `json:"result"`
	}
	if json.Unmarshal(body, &rpc) != nil || rpc.Result == nil {
		return
	}
	if code == 408 {
		reason := errorDetail(rpc.Result)
		if reason == "" || strings.EqualFold(reason, "Request Timeout") {
			if data, ok := rpc.Result["data"].(map[string]interface{}); ok {
				reason = errorDetail(data)
			}
		}
		setMessage(timeoutDetail(req, opts, time.Since(started), "server timeout", reason))
		return
	}
	setMessage(serverErrorMessage(req.Method(), rpc.Result, false))
}

func serverErrorMessage(method string, fields map[string]interface{}, rpcError bool) string {
	prefix := internalServerError + ": " + method + ": "
	detail := errorDetail(fields)
	if detail != "" && !rpcError {
		return prefix + detail
	}
	// A result's data can contain arbitrary business data, not an error.
	var reason string
	if data, ok := fields["data"].(map[string]interface{}); ok {
		reason = errorDetail(data)
	} else if text, ok := fields["data"].(string); ok && !genericServerError(text) {
		text = strings.TrimSpace(text)
		if rpcError || strings.HasPrefix(text, "-ERR ") {
			reason = text
		}
	}
	if detail == "" {
		detail = reason
	} else if reason != "" && reason != detail {
		detail += ": " + reason
	}
	if detail != "" {
		return prefix + detail
	}
	text := prefix + "server returned no error details"
	var ids []string
	for _, key := range []string{"node_uuid", "uuid"} {
		if id, _ := fields[key].(string); id != "" {
			ids = append(ids, key+"="+id)
		}
	}
	if len(ids) > 0 {
		text += " (" + strings.Join(ids, ", ") + ")"
	}
	return text
}

func errorDetail(fields map[string]interface{}) string {
	for _, key := range []string{"detail", "cause", "reason", "error", "msg", "message"} {
		if text, ok := fields[key].(string); ok && !genericServerError(text) {
			return strings.TrimSpace(text)
		}
	}
	if nested, ok := fields["error"].(map[string]interface{}); ok {
		return errorDetail(nested)
	}
	return ""
}

func (r *Request) Marshal() []byte {
	b, _ := json.Marshal(r)
	return b
}

func (r *Request) RawMessage() *json.RawMessage {
	b, _ := json.Marshal(r)
	raw := json.RawMessage(b)
	return &raw
}

// ContextWithID 创建带请求ID的context
func ContextWithID(id string) context.Context {
	ctx := metadata.NewContext(context.Background(),
		metadata.Metadata{
			"request-seq-id": id,
		})
	return ctx
}

// RawMessage .
func RawMessage(data []byte) *json.RawMessage {
	raw := json.RawMessage(data)
	return &raw
}

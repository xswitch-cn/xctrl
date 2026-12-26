package ctrl

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"git.xswitch.cn/xswitch/proto/go/proto/xctrl"
	"git.xswitch.cn/xswitch/proto/xctrl/errors"
	"git.xswitch.cn/xswitch/xctrl/ctrl/nats"
)

type responseConn struct {
	nats.Conn
	body string
	err  error
}

func (c responseConn) Request(string, []byte, time.Duration) (*nats.Message, error) {
	return &nats.Message{Body: []byte(c.body)}, c.err
}

func (c responseConn) Publish(string, []byte, ...nats.PublishOption) error {
	return c.err
}

func TestAsyncPublishError(t *testing.T) {
	conn := responseConn{err: fmt.Errorf("nats: connection closed")}
	svc := xctrl.NewXNodeService("", newClient(conn, false))
	_, err := svc.Answer(context.Background(), &xctrl.AnswerRequest{}, WithAddressDefault(), WithAsync())
	if err == nil {
		t.Fatal("expected publish error")
	}
	e := errors.Parse(err.Error())
	if e.Code != 500 || e.Detail != "XNode.Answer: publish: nats: connection closed" {
		t.Fatal(e)
	}
}

func TestNativeJSResponseError(t *testing.T) {
	conn := responseConn{body: `{"result":{"code":500,"message":"Internal Server Error","data":{"reason":"invalid command","token":"private"}}}`}
	svc := xctrl.NewXNodeService("", newClient(conn, false))
	resp, err := svc.NativeJSAPI(context.Background(), &xctrl.XNativeJSRequest{}, WithAddressDefault())
	if err != nil {
		t.Fatal(err)
	}
	if resp.Code != 500 || resp.Message != "Internal Server Error: XNode.NativeJSAPI: invalid command" || resp.Data == nil {
		t.Fatalf("unexpected NativeJSAPI response: %+v", resp)
	}
}

func TestResponseMessage(t *testing.T) {
	for _, tt := range []struct {
		name    string
		result  string
		code    int32
		message string
	}{
		{"detail", `{"code":500,"message":"Internal Server Error","detail":"channel not found"}`, 500, "Internal Server Error: XNode.Answer: channel not found"},
		{"nested error", `{"code":500,"error":{"message":"media not ready"}}`, 500, "Internal Server Error: XNode.Answer: media not ready"},
		{"no detail", `{"code":500,"message":"Internal Server Error","node_uuid":"n1","uuid":"c1","data":{"token":"private"}}`, 500, "Internal Server Error: XNode.Answer: server returned no error details (node_uuid=n1, uuid=c1)"},
		{"specific message", `{"code":500,"message":"channel already answered"}`, 500, "channel already answered"},
		{"other code", `{"code":408,"message":"Internal Server Error","detail":"ignored"}`, 408, "Internal Server Error"},
		{"success", `{"code":200,"message":"OK"}`, 200, "OK"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			conn := responseConn{body: `{"jsonrpc":"2.0","id":"1","result":` + tt.result + `}`}
			svc := xctrl.NewXNodeService("", newClient(conn, false))
			resp, err := svc.Answer(context.Background(), &xctrl.AnswerRequest{}, WithAddressDefault())
			if err != nil {
				t.Fatal(err)
			}
			if resp.Code != tt.code || resp.Message != tt.message {
				t.Fatalf("got (%d, %q), want (%d, %q)", resp.Code, resp.Message, tt.code, tt.message)
			}
		})
	}
}

func TestDialResponseCause(t *testing.T) {
	conn := responseConn{body: `{"jsonrpc":"2.0","id":"1","result":{"code":500,"message":"Internal Server Error","cause":"USER_BUSY","uuid":"c1"}}`}
	svc := xctrl.NewXNodeService("", newClient(conn, false))
	resp, err := svc.Dial(context.Background(), &xctrl.DialRequest{}, WithAddressDefault())
	if err != nil {
		t.Fatal(err)
	}
	if resp.Code != 500 || !strings.Contains(resp.Message, "USER_BUSY") || resp.Cause != "USER_BUSY" || resp.Uuid != "c1" {
		t.Fatalf("unexpected dial response: %v", resp)
	}
}

func TestClientErrorDetail(t *testing.T) {
	for _, tt := range []struct {
		name string
		conn responseConn
		code int32
		want string
	}{
		{"rpc string", responseConn{body: `{"error":"channel does not exist"}`}, 500, "channel does not exist"},
		{"rpc internal error", responseConn{body: `{"error":{"code":-32603,"message":"Internal error","data":"media stream closed"}}`}, 500, "media stream closed"},
		{"rpc code only", responseConn{body: `{"error":{"code":-32000}}`}, 500, "-32000"},
		{"encoded error", responseConn{body: `{"error":"{\"code\":500,\"detail\":\"disk full\"}"}`}, 500, "disk full"},
		{"plain error", responseConn{body: `{"error":"Internal Server Error"}`}, 500, "XNode.Answer: server returned no error details"},
		{"encoded rpc error", responseConn{body: `{"error":"{\"code\":404,\"detail\":\"node missing\"}"}`}, 500, "node missing"},
		{"rpc error", responseConn{body: `{"error":{"code":500,"message":"Internal Server Error","data":{"detail":"channel not found"}}}`}, 500, "channel not found"},
		{"rpc error text", responseConn{body: `{"error":{"code":500,"message":"Internal Server Error","data":"node offline"}}`}, 500, "node offline"},
		{"request", responseConn{err: fmt.Errorf("nats: no responders available for request")}, 500, "XNode.Answer: request: nats: no responders"},
		{"decode", responseConn{body: `{"result":`}, 500, "XNode.Answer: decode response: unexpected end of JSON input"},
		{"timeout", responseConn{err: fmt.Errorf("nats: timeout")}, 408, "nats: timeout"},
		{"cancel", responseConn{err: context.Canceled}, 499, "context canceled"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			svc := xctrl.NewXNodeService("", newClient(tt.conn, false))
			resp, err := svc.Answer(context.Background(), &xctrl.AnswerRequest{}, WithAddressDefault())
			if err == nil || resp != nil {
				t.Fatalf("expected service error, got (%v, %v)", resp, err)
			}
			// Channel methods derive Response.Code and Response.Message from these fields.
			e := errors.Parse(err.Error())
			if e.Code != tt.code || !strings.Contains(e.Detail, tt.want) {
				t.Fatalf("got (%d, %q), want %d containing %q", e.Code, e.Detail, tt.code, tt.want)
			}
		})
	}
}

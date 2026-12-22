package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
)

// fakeAPI is a local Messages API. It lets us see the request body the CLI
// builds and produce API errors without spending quota. The child gets a dummy
// key, and request headers are never read or stored.
type fakeAPI struct {
	URL    string
	Bodies chan map[string]any
	Paths  chan string
	n      atomic.Int32
}

func startFake(mode string) *fakeAPI {
	f := &fakeAPI{Bodies: make(chan map[string]any, 64), Paths: make(chan string, 256)}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	f.URL = "http://" + l.Addr().String()
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		select {
		case f.Paths <- r.Method + " " + r.URL.Path:
		default:
		}
		if !strings.HasSuffix(r.URL.Path, "/messages") {
			http.Error(w, "{}", 404)
			return
		}
		var m map[string]any
		json.Unmarshal(b, &m)
		select {
		case f.Bodies <- m:
		default:
		}
		fail := func(code int, typ, msg string) {
			w.Header().Set("content-type", "application/json")
			w.WriteHeader(code)
			fmt.Fprintf(w, `{"type":"error","error":{"type":%q,"message":%q}}`, typ, msg)
		}
		switch mode {
		case "429":
			fail(429, "rate_limit_error", "This request would exceed your rate limit.")
			return
		case "529":
			fail(529, "overloaded_error", "Overloaded")
			return
		case "500":
			fail(500, "api_error", "Internal server error")
			return
		case "401":
			fail(401, "authentication_error", "invalid x-api-key")
			return
		}
		w.Header().Set("content-type", "text/event-stream")
		ev := func(t, d string) { fmt.Fprintf(w, "event: %s\ndata: %s\n\n", t, d); w.(http.Flusher).Flush() }
		ev("message_start", `{"type":"message_start","message":{"id":"msg_fake","type":"message","role":"assistant","model":"claude-haiku-5-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":1}}}`)
		if mode == "thinking" { // block shape from the public Messages API, not from a real answer
			ev("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`)
			ev("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hidden"}}`)
			ev("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"AAAA"}}`)
			ev("content_block_stop", `{"type":"content_block_stop","index":0}`)
		}
		ev("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
		ev("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"first line\nsecond"}}`)
		if mode == "midstream" {
			ev("error", `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`)
			return
		}
		if mode == "stall" {
			<-r.Context().Done()
			return
		}
		ev("content_block_stop", `{"type":"content_block_stop","index":0}`)
		ev("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":5}}`)
		ev("message_stop", `{"type":"message_stop"}`)
	}))
	return f
}

func (f *fakeAPI) env() []string {
	return []string{"ANTHROPIC_BASE_URL=" + f.URL, "ANTHROPIC_API_KEY=dummy-not-a-key"}
}

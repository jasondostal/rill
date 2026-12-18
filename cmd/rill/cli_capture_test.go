package main

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRememberWire(t *testing.T) {
	type example struct {
		args        []string
		input, want string
	}
	for _, tc := range []example{
		{[]string{"remember", "New wording."}, "", "New wording."},
		{[]string{"remember"}, "   Unedited.\n\n☕\n", "   Unedited.\n\n☕\n"},
		{[]string{"remember"}, `{"memory":"Single field"}`, "Single field"},
		{[]string{"remember", "--text"}, `{"version":3}`, `{"version":3}`},
		{[]string{"remember"}, `{"summary":"Should fail","kind":"fact"}`, ""},
		{[]string{"remember"}, `{"memory":"Do not drop","open":true}`, ""},
		{[]string{"remember"}, "   \n", ""},
	} {
		count := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			count++
			var fields map[string]string
			err := json.NewDecoder(r.Body).Decode(&fields)
			if r.Method != "POST" || r.URL.RequestURI() != "/api/remember" || err != nil || !maps.Equal(fields, map[string]string{"memory": tc.want}) {
				t.Error("unexpected capture", fields, err)
			}
			if r.Header.Get("X-LLM-Model") != "fixture" || r.Header.Get("X-Rill-Project") != "garden" {
				t.Error("missing attribution headers")
			}
			_, _ = io.WriteString(w, `{"memory_id":"memory:test"}`)
		}))
		t.Setenv("RILL_TOKEN", "fixture")
		t.Setenv("RILL_HOST", srv.URL)
		cli := BuildCommands()
		cli.SetArgs(append(tc.args, "--project", "garden", "--model", "fixture"))
		cli.SetIn(strings.NewReader(tc.input))
		cli.SetOut(io.Discard)
		err := cli.Execute()
		srv.Close()
		if tc.want == "" && (err == nil || count != 0) || tc.want != "" && (err != nil || count != 1) {
			t.Fatalf("capture %q sent %d times: %v", tc.want, count, err)
		}
	}
}

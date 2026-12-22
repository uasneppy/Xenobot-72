package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testToken = "111111:throwaway-secret_value"
	testGroup = int64(-1001234567890)
	otherChat = int64(-1009999999999)
	memberID  = int64(5550001)
)

type fakeCall struct {
	method string
	params map[string]string
}

// fakeTelegram answers Bot API calls. Each waiting getUpdates (timeout above 0)
// gets the next scripted batch; a drain (timeout 0) gets nothing.
type fakeTelegram struct {
	mu      sync.Mutex
	server  *httptest.Server
	calls   []fakeCall
	batches [][]string
	results map[string][]string // method -> results, the last one repeats
	errors  map[string]string   // method -> error description
	onIdle  func()              // called when a waiting poll finds no batch left
	onWait  func(*typist)       // what the person types while the program waits
	polls   int                 // getUpdates calls
	lost    bool                // every waiting poll fails, as without a connection
	nextID  int
}

func newFake(t *testing.T) *fakeTelegram {
	t.Helper()
	f := &fakeTelegram{errors: map[string]string{}, results: map[string][]string{
		"getMe":          {`{"id":111111,"is_bot":true,"first_name":"Robot","username":"lt_bot","supports_join_request_queries":true}`},
		"getWebhookInfo": {`{"url":""}`},
		"getChat":        {`{"id":-1001234567890,"type":"supergroup","title":"Secret Club","accent_color_id":0,"max_reaction_count":1,"guard_bot":{"id":111111,"is_bot":true,"first_name":"Robot"}}`},
		"getChatMember":  {adminMember},
		"sendMessage":    {`{"message_id":0,"ephemeral_message_id":77,"date":1,"chat":{"id":-1001234567890,"type":"supergroup"}}`},
	}}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

const adminMember = `{"status":"administrator","user":{"id":111111,"is_bot":true,"first_name":"Robot"},"can_invite_users":true,"can_manage_tags":true}`

func member(tag string) string {
	return `{"status":"member","user":{"id":5550001,"is_bot":false,"first_name":"Olena","username":"olena_k"},"tag":` + strconv.Quote(tag) + `}`
}

func (f *fakeTelegram) serve(w http.ResponseWriter, r *http.Request) {
	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	_ = r.ParseMultipartForm(1 << 20)
	params := map[string]string{}
	if r.MultipartForm != nil {
		for k, v := range r.MultipartForm.Value {
			params[k] = v[0]
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if method == "getUpdates" {
		f.updates(w, params)
		return
	}
	f.calls = append(f.calls, fakeCall{method, params})
	if d, ok := f.errors[method]; ok {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 400, "description": d})
		return
	}
	result := "true"
	if queue := f.results[method]; len(queue) > 0 {
		result = queue[0]
		if len(queue) > 1 {
			f.results[method] = queue[1:]
		}
	}
	_, _ = w.Write([]byte(`{"ok":true,"result":` + result + `}`))
}

func (f *fakeTelegram) updates(w http.ResponseWriter, params map[string]string) {
	f.polls++
	if f.lost && params["timeout"] != "" {
		_, _ = w.Write([]byte(`{"ok":false,"error_code":502,"description":"Bad Gateway"}`))
		return
	}
	var batch []string
	if params["timeout"] != "" {
		if len(f.batches) == 0 {
			if f.onIdle != nil {
				f.onIdle()
			}
		} else {
			batch, f.batches = f.batches[0], f.batches[1:]
		}
	}
	for i := range batch {
		f.nextID++
		batch[i] = `{"update_id":` + strconv.Itoa(f.nextID) + `,` + batch[i] + `}`
	}
	_, _ = w.Write([]byte(`{"ok":true,"result":[` + strings.Join(batch, ",") + `]}`))
}

func (f *fakeTelegram) called(method string) []map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]string
	for _, c := range f.calls {
		if c.method == method {
			out = append(out, c.params)
		}
	}
	return out
}

func joinRequest(chat int64, queryID string) string {
	q := ""
	if queryID != "" {
		q = `,"query_id":"` + queryID + `"`
	}
	return `"chat_join_request":{"chat":{"id":` + strconv.FormatInt(chat, 10) + `,"type":"supergroup"},"from":{"id":5550001,"is_bot":false,"first_name":"Olena","last_name":"Kovalenko","username":"olena_k"},"user_chat_id":5550001,"date":1` + q + `}`
}

func command(chat int64, text string) string {
	return `"message":{"message_id":41,"date":1,"chat":{"id":` + strconv.FormatInt(chat, 10) + `,"type":"supergroup"},"from":{"id":5550001,"is_bot":false,"first_name":"Olena","username":"olena_k"},"text":"` + text + `"}`
}

type result struct {
	code    int
	screen  string
	report  string
	reports int
}

// typist is the person: a line is typed only when a question is on the screen.
type typist struct {
	answers []string
	w       *io.PipeWriter
}

func (p *typist) prompted() {
	if len(p.answers) == 0 {
		_ = p.w.Close()
		return
	}
	line := p.answers[0]
	p.answers = p.answers[1:]
	p.typeLine(line)
}

func (p *typist) typeLine(line string) { _, _ = p.w.Write([]byte(line + "\n")) }

func testConfig(t *testing.T, f *fakeTelegram, input string, out io.Writer) config {
	t.Helper()
	r, w := io.Pipe()
	t.Cleanup(func() { _ = r.Close() })
	p := &typist{w: w}
	if input != "" {
		p.answers = strings.Split(strings.TrimSuffix(input, "\n"), "\n")
	}
	return config{
		getenv: func(k string) string { return map[string]string{"LIVETEST_TOKEN": testToken}[k] },
		dir:    t.TempDir(), apiURL: f.server.URL, in: r, out: out,
		waitLimit: 300 * time.Millisecond,
		prompted: func(waiting bool) {
			if !waiting {
				p.prompted()
			} else if f.onWait != nil {
				f.onWait(p)
			}
		},
	}
}

// runLive runs the program against the fake with scripted answers. The first
// answer, "yes, this is my throwaway bot", is added, and the language is English
// unless args say otherwise.
func runLive(ctx context.Context, t *testing.T, f *fakeTelegram, input string, args ...string) result {
	t.Helper()
	var out bytes.Buffer
	cfg := testConfig(t, f, "y\n"+input, &out)
	dir := cfg.dir
	if !slices.Contains(args, "-lang") {
		args = append(args, "-lang", "en")
	}
	res := result{code: run(ctx, args, cfg), screen: out.String()}
	files, err := filepath.Glob(filepath.Join(dir, "livetest-*.txt"))
	if err != nil {
		t.Fatal(err)
	}
	res.reports = len(files)
	if len(files) == 1 {
		b, err := os.ReadFile(files[0])
		if err != nil {
			t.Fatal(err)
		}
		res.report = string(b)
		if !strings.Contains(res.screen, files[0]) {
			t.Errorf("the report path %s is not printed", files[0])
		}
	}
	return res
}

func groupArg() []string { return []string{"-group", strconv.FormatInt(testGroup, 10)} }

func yes(n int) string { return strings.Repeat("y\n", n) }

func mustContain(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(text, p) {
			t.Errorf("missing %q in:\n%s", p, text)
		}
	}
}

func mustNotContain(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if strings.Contains(text, p) {
			t.Errorf("must not contain %q:\n%s", p, text)
		}
	}
}

func newTestSession(t *testing.T, f *fakeTelegram) *session {
	t.Helper()
	s, err := newSession(testToken, testGroup, testConfig(t, f, "", &bytes.Buffer{}))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

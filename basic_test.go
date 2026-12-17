package main

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// basicFake - Jira/Confluence, принимающие Basic ivan:good и Bearer good.
// Неверный пароль - 401 с X-Seraph-LoginReason, как у настоящего Seraph.
type basicFake struct {
	mu      sync.Mutex
	auths   []string
	captcha bool // отвечать как после нескольких неверных паролей
	srv     *httptest.Server
}

var goodBasic = "Basic " + base64.StdEncoding.EncodeToString([]byte("ivan:good"))

func newBasicFake(t *testing.T) *basicFake {
	f := &basicFake{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		f.mu.Lock()
		f.auths = append(f.auths, auth)
		captcha := f.captcha
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json;charset=UTF-8")
		switch {
		case captcha:
			w.Header().Set("X-Seraph-LoginReason", "AUTHENTICATION_DENIED")
			w.Header().Set("X-Authentication-Denied-Reason", "CAPTCHA_CHALLENGE; login-url=/login.jsp")
			w.WriteHeader(403)
			w.Write([]byte(`{"message":"CAPTCHA_CHALLENGE"}`))
			return
		case auth != goodBasic && auth != "Bearer good":
			if strings.HasPrefix(auth, "Basic ") {
				w.Header().Set("X-Seraph-LoginReason", "AUTHENTICATED_FAILED")
			}
			w.WriteHeader(401)
			w.Write([]byte(`{"statusCode":401,"message":"Not authorized"}`))
			return
		}
		switch r.URL.Path {
		case "/rest/api/2/issue/ABC-1":
			w.Write([]byte(`{"key":"ABC-1","fields":{"summary":"Отчёт","status":{"name":"В работе"}}}`))
		case "/rest/api/2/issue/ABC-2":
			// нет прав на задачу: 403 без заголовка Seraph - это не отказ во входе
			w.WriteHeader(403)
			w.Write([]byte(`{"errorMessages":["Нет прав на просмотр"]}`))
		case "/rest/api/content/123":
			w.Write([]byte(`{"id":"123","type":"page","title":"Спека","space":{"key":"DEV"},"version":{"number":1},"body":{"storage":{"value":"<p>x</p>"}}}`))
		default:
			w.WriteHeader(404)
			w.Write([]byte(`{"message":"No content found"}`))
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *basicFake) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.auths...)
}

func basicTS(f *basicFake, user, password, token string) *toolset {
	return newToolset(config{
		ConfURL: f.srv.URL, ConfUser: user, ConfPassword: password, ConfToken: token,
		JiraURL: f.srv.URL, JiraUser: user, JiraPassword: password, JiraToken: token,
		WriteSpaces: map[string]bool{}, JiraWrite: map[string]bool{},
	})
}

func TestBasicAuthSent(t *testing.T) {
	f := newBasicFake(t)
	// заданы и пароль, и токен: входим по паролю
	ts := basicTS(f, "ivan", "good", "tok")
	if out, isErr := call(t, ts, "atl", map[string]any{"action": "jira_issue", "key": "ABC-1"}); isErr {
		t.Fatal(out)
	}
	if out, isErr := call(t, ts, "atl", map[string]any{"action": "conf_page", "id": "123"}); isErr {
		t.Fatal(out)
	}
	got := f.seen()
	if len(got) == 0 {
		t.Fatal("запросов нет")
	}
	for _, a := range got {
		if a != goodBasic {
			t.Fatalf("ожидался Basic ivan:good, ушло %q", a)
		}
	}
}

func TestBasicWrongPasswordSentOnce(t *testing.T) {
	f := newBasicFake(t)
	ts := basicTS(f, "ivan", "bad", "")
	out, isErr := call(t, ts, "atl", map[string]any{"action": "jira_issue", "key": "ABC-1"})
	if !isErr || !strings.Contains(out, "401") || !strings.Contains(out, "ATL_JIRA_PASSWORD") || !strings.Contains(out, "больше не отправляет") {
		t.Fatalf("первый отказ: %s", out)
	}
	if strings.Contains(out, "bad") {
		t.Fatalf("пароль в ответе: %s", out)
	}
	if n := len(f.seen()); n != 1 {
		t.Fatalf("после первого отказа ушло %d запросов", n)
	}
	// повторный вызов и копия клиента (скачивание) - в сеть не идут
	out, isErr = call(t, ts, "atl", map[string]any{"action": "jira_issue", "key": "ABC-1"})
	if !isErr || !strings.HasPrefix(out, "Jira: HTTP 401") || !strings.Contains(out, "не приняты") {
		t.Fatalf("повтор: %s", out)
	}
	if _, err := ts.jira.fetchRaw("/secure/attachment/1/a.txt", false); err == nil {
		t.Fatal("копия клиента прошла мимо отказа")
	}
	if n := len(f.seen()); n != 1 {
		t.Fatalf("пароль отправлен повторно: %d запросов", n)
	}
	// Confluence входит отдельно и свою попытку ещё имеет
	call(t, ts, "atl", map[string]any{"action": "conf_page", "id": "123"})
	if n := len(f.seen()); n != 2 {
		t.Fatalf("Confluence: ожидался 1 свой запрос, всего %d", n)
	}
}

func TestBasicCaptcha(t *testing.T) {
	f := newBasicFake(t)
	f.captcha = true
	ts := basicTS(f, "ivan", "good", "")
	out, isErr := call(t, ts, "atl", map[string]any{"action": "jira_issue", "key": "ABC-1"})
	if !isErr || !strings.Contains(out, "CAPTCHA") || !strings.Contains(out, "в браузере") {
		t.Fatalf("CAPTCHA: %s", out)
	}
	call(t, ts, "atl", map[string]any{"action": "jira_issue", "key": "ABC-1"})
	if n := len(f.seen()); n != 1 {
		t.Fatalf("после CAPTCHA ушло %d запросов", n)
	}
}

func TestBasicForbiddenObjectIsNotLoginFailure(t *testing.T) {
	f := newBasicFake(t)
	ts := basicTS(f, "ivan", "good", "")
	out, isErr := call(t, ts, "atl", map[string]any{"action": "jira_issue", "key": "ABC-2"})
	if !isErr || !strings.Contains(out, "403") || strings.Contains(out, "больше не отправляет") {
		t.Fatalf("403 на объект: %s", out)
	}
	if out, isErr := call(t, ts, "atl", map[string]any{"action": "jira_issue", "key": "ABC-1"}); isErr {
		t.Fatalf("после 403 на объект вход заблокирован: %s", out)
	}
}

func TestBasicHalfConfigured(t *testing.T) {
	f := newBasicFake(t)
	cases := []struct{ user, password, want string }{
		{"ivan", "", "не задан пароль ATL_JIRA_PASSWORD"},
		{"", "good", "не задан логин ATL_JIRA_USER"},
		{"", "", "ни токен ATL_JIRA_TOKEN, ни логин с паролем"},
	}
	for _, c := range cases {
		ts := basicTS(f, c.user, c.password, "")
		out, isErr := call(t, ts, "atl", map[string]any{"action": "jira_issue", "key": "ABC-1"})
		if !isErr || !strings.Contains(out, "Jira не настроено") || !strings.Contains(out, c.want) {
			t.Fatalf("%+v: %s", c, out)
		}
	}
	if n := len(f.seen()); n != 0 {
		t.Fatalf("ненастроенный клиент ушёл в сеть: %d", n)
	}
}

func TestTokenUnaffectedByBasicGuard(t *testing.T) {
	f := newBasicFake(t)
	ts := basicTS(f, "", "", "bad")
	out, _ := call(t, ts, "atl", map[string]any{"action": "jira_issue", "key": "ABC-1"})
	if !strings.Contains(out, "PAT") {
		t.Fatalf("401 токена: %s", out)
	}
	// у токена нет CAPTCHA: после исправления токена запросы идут как раньше
	ts.jira.token = "good"
	if out, isErr := call(t, ts, "atl", map[string]any{"action": "jira_issue", "key": "ABC-1"}); isErr {
		t.Fatal(out)
	}
	for _, a := range f.seen() {
		if !strings.HasPrefix(a, "Bearer ") {
			t.Fatalf("в режиме токена ушло %q", a)
		}
	}
}

func TestStartLineHidesPassword(t *testing.T) {
	cfg := config{
		ConfURL: "https://wiki.example.com", ConfToken: "tok-secret",
		JiraURL: "https://jira.example.com", JiraUser: "ivan", JiraPassword: "S3cr3t-pass", JiraToken: "tok2",
		WriteSpaces: map[string]bool{}, JiraWrite: map[string]bool{},
	}
	line := startLine(cfg)
	for _, secret := range []string{"S3cr3t-pass", "tok-secret", "tok2"} {
		if strings.Contains(line, secret) {
			t.Fatalf("секрет %q в строке старта: %s", secret, line)
		}
	}
	for _, want := range []string{serverVersion, `логин "ivan", пароль задан, токен не используется`, "вход: токен"} {
		if !strings.Contains(line, want) {
			t.Fatalf("нет %q в строке старта: %s", want, line)
		}
	}
}

package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// client — единственная точка выхода в сеть. Гард записи стоит здесь:
// пока запись выключена, наружу не уходит ничего, кроме GET.
type client struct {
	product    string // "Confluence" | "Jira"
	base       string
	token      string
	user       string // логин и пароль заданы - вход Basic вместо токена
	password   string
	allowWrite bool
	allowHTML  bool // для fetchRaw: файл сам по себе HTML
	initErr    error
	http       *http.Client
	// login - отказ во входе по паролю. Указатель: копии клиента
	// (fetchRaw, rich-фильтры) видят тот же отказ.
	login *loginGuard
}

// loginGuard - пароль не отправляется повторно после отказа: после нескольких
// неверных попыток Jira и Confluence требуют CAPTCHA, а домен блокирует учётку.
// Отказ держится до перезапуска сервера (новый пароль всё равно требует перезапуска).
type loginGuard struct {
	mu     sync.Mutex
	failed error
}

func (g *loginGuard) get() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.failed
}

func (g *loginGuard) set(err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.failed == nil {
		g.failed = err
	}
}

var errWriteDisabled = errors.New("запись выключена: сервер запущен без ATL_ALLOW_WRITE")

func newClient(product, base, token string, allowWrite, insecure bool, caFile string) *client {
	c := &client{product: product, base: base, token: token, allowWrite: allowWrite, login: &loginGuard{}}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	switch {
	case insecure:
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // явный флаг пользователя
	case caFile != "":
		pool, err := loadCAPool(caFile)
		if err != nil {
			c.initErr = err
		} else {
			tr.TLSClientConfig = &tls.Config{RootCAs: pool}
		}
	}
	c.http = &http.Client{Timeout: 60 * time.Second, Transport: tr}
	return c
}

// loadCAPool — системные корневые плюс сертификаты из файла (PEM или DER, .cer/.crt/.pem).
// Go на Windows/macOS при дополненном системном пуле проверяет и системой, и добавленными.
func loadCAPool(path string) (*x509.CertPool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("ATL_CA_FILE: %v", err)
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	added := 0
	rest := data
	for {
		var blk *pem.Block
		blk, rest = pem.Decode(rest)
		if blk == nil {
			break
		}
		if cert, err := x509.ParseCertificate(blk.Bytes); err == nil {
			pool.AddCert(cert)
			added++
		}
	}
	if added == 0 {
		if cert, err := x509.ParseCertificate(data); err == nil { // DER
			pool.AddCert(cert)
			added++
		}
	}
	if added == 0 {
		return nil, fmt.Errorf("ATL_CA_FILE %s: сертификатов не найдено (нужен .cer/.crt/.pem в Base-64 или DER)", path)
	}
	return pool, nil
}

// withLogin - вход по логину и паролю (Basic). Заданы оба - токен не используется.
func (c *client) withLogin(user, password string) *client {
	c.user, c.password = user, password
	return c
}

func (c *client) basic() bool { return c.user != "" && c.password != "" }

// envPrefix - префикс переменных этого продукта для текстов ошибок.
func (c *client) envPrefix() string {
	if c.product == "Jira" {
		return "ATL_JIRA_"
	}
	return "ATL_CONF_"
}

// credName - чем входим, для подсказок.
func (c *client) credName() string {
	if c.basic() {
		return "логин и пароль"
	}
	return "токен"
}

func (c *client) configured() error {
	if c == nil || c.base == "" {
		return fmt.Errorf("не настроено: не задан URL")
	}
	p := c.envPrefix()
	switch {
	case c.user != "" && c.password == "":
		return fmt.Errorf("не настроено: задан логин %sUSER, но не задан пароль %sPASSWORD", p, p)
	case c.user == "" && c.password != "":
		return fmt.Errorf("не настроено: задан пароль %sPASSWORD, но не задан логин %sUSER", p, p)
	case c.user == "" && c.token == "":
		return fmt.Errorf("не настроено: не задан ни токен %sTOKEN, ни логин с паролем %sUSER + %sPASSWORD", p, p, p)
	}
	if c.initErr != nil {
		return c.initErr
	}
	return nil
}

// loginRefused - ответ означает отказ во входе по паролю. 401 при Basic - всегда отказ;
// 403 - только с заголовком Seraph (иначе это «нет прав на объект»).
func loginRefused(resp *http.Response) (bool, bool) {
	reason := strings.ToUpper(resp.Header.Get("X-Seraph-LoginReason"))
	denied := strings.Contains(reason, "AUTHENTICATION_DENIED") ||
		strings.Contains(strings.ToUpper(resp.Header.Get("X-Authentication-Denied-Reason")), "CAPTCHA")
	switch {
	case resp.StatusCode == 401:
		return true, denied
	case resp.StatusCode == 403 && (denied || strings.Contains(reason, "AUTHENTICATED_FAILED")):
		return true, denied
	}
	return false, false
}

func (c *client) loginError(code int, captcha bool) error {
	p := c.envPrefix()
	var msg string
	if captcha {
		msg = fmt.Sprintf("%s: HTTP %d - вход по паролю для %q запрещён до прохождения CAPTCHA. Войди в %s этим логином в браузере (с CAPTCHA), затем перезапусти Claude через трей. До перезапуска сервер пароль больше не отправляет",
			c.product, code, c.user, c.product)
	} else {
		msg = fmt.Sprintf("%s: HTTP %d - логин или пароль не приняты (логин %q). Проверь %sUSER и %sPASSWORD (сменился доменный пароль?), затем перезапусти Claude через трей. До перезапуска сервер пароль больше не отправляет: после нескольких неверных попыток %s требует CAPTCHA",
			c.product, code, c.user, p, p, c.product)
	}
	return &httpErr{Code: code, msg: msg}
}

func (c *client) do(method, path string, query url.Values, body any) ([]byte, error) {
	var raw []byte
	ct := ""
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		raw, ct = buf, "application/json; charset=utf-8"
	}
	return c.send(method, path, query, ct, raw)
}

// send — запрос с ответом в JSON.
func (c *client) send(method, path string, query url.Values, contentType string, body []byte) ([]byte, error) {
	return c.core(method, path, query, contentType, body, true)
}

// fetchRaw — GET двоичного содержимого (вложения).
func (c *client) fetchRaw(path string, allowHTML bool) ([]byte, error) {
	c2 := *c
	c2.allowHTML = allowHTML
	return c2.core(http.MethodGet, path, nil, "", nil, false)
}

// core — единственный выход в сеть; гард записи здесь.
func (c *client) core(method, path string, query url.Values, contentType string, body []byte, wantJSON bool) ([]byte, error) {
	if err := c.configured(); err != nil {
		return nil, fmt.Errorf("%s %w", c.productName(), err)
	}
	if err := c.login.get(); err != nil {
		return nil, err // отказ во входе по паролю: пароль больше не отправляется
	}
	if method != http.MethodGet && !c.allowWrite {
		return nil, errWriteDisabled
	}
	u := c.base + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, u, rdr)
	if err != nil {
		return nil, err
	}
	if c.basic() {
		req.SetBasicAuth(c.user, c.password)
	} else {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Atlassian-Token", "no-check")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "x509") || strings.Contains(msg, "certificate") {
			flag := "ATL_CONF_INSECURE_TLS"
			if c.product == "Jira" {
				flag = "ATL_JIRA_INSECURE_TLS"
			}
			return nil, fmt.Errorf("%s: сертификат сервера не прошёл проверку (%v). Укажи корпоративный сертификат в ATL_CA_FILE или отключи проверку: %s=true", c.product, err, flag)
		}
		return nil, fmt.Errorf("%s недоступен (%v). Проверь URL и VPN", c.product, err)
	}
	defer resp.Body.Close()
	if c.basic() {
		if refused, captcha := loginRefused(resp); refused {
			err := c.loginError(resp.StatusCode, captcha)
			c.login.set(err)
			return nil, err
		}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAttach+1))
	if err != nil {
		return nil, err
	}
	ct := resp.Header.Get("Content-Type")
	if !wantJSON && !c.allowHTML && strings.Contains(ct, "text/html") && resp.StatusCode < 300 {
		return nil, fmt.Errorf("%s вернул HTML вместо файла — похоже на страницу входа. Проверь %s и VPN", c.product, c.credName())
	}
	if resp.StatusCode >= 300 {
		return nil, c.httpError(resp.StatusCode, ct, data)
	}
	if len(data) > maxAttach {
		return nil, fmt.Errorf("%s: ответ больше %d МБ — не принят", c.product, maxAttach>>20)
	}
	if wantJSON && len(data) > 0 && !strings.Contains(ct, "json") {
		return nil, fmt.Errorf("%s вернул %s вместо JSON — похоже на страницу входа или прокси. Проверь URL (корень сервера) и VPN", c.product, firstWord(ct))
	}
	return data, nil
}

func (c *client) productName() string { return c.product }

func firstWord(s string) string {
	if i := strings.IndexAny(s, "; "); i > 0 {
		return s[:i]
	}
	if s == "" {
		return "ответ без типа"
	}
	return s
}

func (c *client) httpError(code int, ct string, data []byte) error {
	msg := ""
	if strings.Contains(ct, "json") {
		var e struct {
			Message       string            `json:"message"`
			ErrorMessages []string          `json:"errorMessages"`
			Errors        map[string]string `json:"errors"`
			Data          struct {
				Errors []struct {
					Message struct {
						Key         string `json:"key"`
						Translation string `json:"translation"`
					} `json:"message"`
				} `json:"errors"`
			} `json:"data"`
		}
		if json.Unmarshal(data, &e) == nil {
			parts := []string{}
			if e.Message != "" {
				parts = append(parts, e.Message)
			}
			parts = append(parts, e.ErrorMessages...)
			for k, v := range e.Errors {
				parts = append(parts, k+": "+v)
			}
			for _, de := range e.Data.Errors {
				if de.Message.Translation != "" {
					parts = append(parts, de.Message.Translation)
				} else if de.Message.Key != "" {
					parts = append(parts, de.Message.Key)
				}
			}
			msg = strings.Join(parts, "; ")
		}
	}
	if msg == "" {
		msg = strings.TrimSpace(string(data))
		if len(msg) > 300 || strings.HasPrefix(msg, "<") {
			msg = ""
		}
	}
	hint := ""
	switch code {
	case 401:
		hint = "токен не принят — проверь PAT (не истёк ли, тот ли сервер)"
		if c.basic() {
			hint = "логин или пароль не приняты"
		}
	case 403:
		hint = "нет прав на это действие или объект"
	case 404:
		hint = "не найдено (или нет прав на просмотр)"
	case 409:
		hint = "конфликт версий — страницу изменили, перечитай"
	}
	out := fmt.Sprintf("%s: HTTP %d", c.product, code)
	if hint != "" {
		out += " — " + hint
	}
	if msg != "" {
		out += ". " + msg
	}
	return &httpErr{Code: code, msg: out}
}

// httpErr - ошибка HTTP с кодом: conf_patch по 409 перечитывает страницу.
type httpErr struct {
	Code int
	msg  string
}

func (e *httpErr) Error() string { return e.msg }

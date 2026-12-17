// atl-mcp — MCP-сервер для Confluence и Jira Server / Data Center (PAT или логин и пароль).
// Только стандартная библиотека Go. Протокол — JSON-RPC по stdio.
package main

import (
	"fmt"
	"log"
	"os"
	"strings"
)

const (
	serverName    = "atl-mcp"
	serverVersion = "0.9.0"
)

type config struct {
	ConfURL      string
	ConfToken    string
	ConfUser     string // логин и пароль заданы - вход Basic вместо токена
	ConfPassword string
	JiraURL      string
	JiraToken    string
	JiraUser     string
	JiraPassword string
	AllowWrite   bool
	WriteSpaces  map[string]bool // пусто = любое пространство
	JiraWrite    map[string]bool // пусто = любой проект
	ConfInsecure bool
	JiraInsecure bool
	CAFile       string
	DownloadDir  string
}

func envBool(name string) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
	return v == "1" || v == "true" || v == "yes" || v == "да"
}

func loadConfig() config {
	cfg := config{
		ConfURL:   strings.TrimRight(strings.TrimSpace(os.Getenv("ATL_CONF_URL")), "/"),
		ConfToken: strings.TrimSpace(os.Getenv("ATL_CONF_TOKEN")),
		ConfUser:  strings.TrimSpace(os.Getenv("ATL_CONF_USER")),
		// пароль не обрезается: пробел на краю может быть его частью
		ConfPassword: os.Getenv("ATL_CONF_PASSWORD"),
		JiraURL:      strings.TrimRight(strings.TrimSpace(os.Getenv("ATL_JIRA_URL")), "/"),
		JiraToken:    strings.TrimSpace(os.Getenv("ATL_JIRA_TOKEN")),
		JiraUser:     strings.TrimSpace(os.Getenv("ATL_JIRA_USER")),
		JiraPassword: os.Getenv("ATL_JIRA_PASSWORD"),
		AllowWrite:   envBool("ATL_ALLOW_WRITE"),
		// ATL_INSECURE_TLS — старый общий флаг, действует на оба
		ConfInsecure: envBool("ATL_CONF_INSECURE_TLS") || envBool("ATL_INSECURE_TLS"),
		JiraInsecure: envBool("ATL_JIRA_INSECURE_TLS") || envBool("ATL_INSECURE_TLS"),
		CAFile:       strings.TrimSpace(os.Getenv("ATL_CA_FILE")),
		WriteSpaces:  map[string]bool{},
		JiraWrite:    map[string]bool{},
		DownloadDir:  strings.TrimSpace(os.Getenv("ATL_DOWNLOAD_DIR")),
	}
	for _, s := range strings.Split(os.Getenv("ATL_JIRA_WRITE_PROJECTS"), ",") {
		if s = strings.TrimSpace(s); s != "" {
			cfg.JiraWrite[strings.ToUpper(s)] = true
		}
	}
	for _, s := range strings.Split(os.Getenv("ATL_WRITE_SPACES"), ",") {
		if s = strings.TrimSpace(s); s != "" {
			cfg.WriteSpaces[strings.ToUpper(s)] = true
		}
	}
	return cfg
}

// authDesc - чем входит продукт, для строки старта. Пароль - только «задан / не задан».
func authDesc(user, password, token string) string {
	if user != "" || password != "" {
		set := "не задан"
		if password != "" {
			set = "задан"
		}
		s := fmt.Sprintf("логин %q, пароль %s", user, set)
		if token != "" {
			s += ", токен не используется"
		}
		return s
	}
	if token != "" {
		return "токен"
	}
	return "не задан"
}

// startLine - строка старта в лог Desktop: по ней видно, какая версия запущена и как входит.
func startLine(cfg config) string {
	spaces := "любые"
	if len(cfg.WriteSpaces) > 0 {
		keys := []string{}
		for k := range cfg.WriteSpaces {
			keys = append(keys, k)
		}
		spaces = strings.Join(keys, ",")
	}
	projects := "любые"
	if len(cfg.JiraWrite) > 0 {
		keys := []string{}
		for k := range cfg.JiraWrite {
			keys = append(keys, k)
		}
		projects = strings.Join(keys, ",")
	}
	return fmt.Sprintf("старт %s %s: confluence=%q (вход: %s) jira=%q (вход: %s) запись=%v пространства записи=%s проекты записи=%s без проверки TLS: conf=%v jira=%v CA=%q",
		serverName, serverVersion, cfg.ConfURL, authDesc(cfg.ConfUser, cfg.ConfPassword, cfg.ConfToken),
		cfg.JiraURL, authDesc(cfg.JiraUser, cfg.JiraPassword, cfg.JiraToken),
		cfg.AllowWrite, spaces, projects, cfg.ConfInsecure, cfg.JiraInsecure, cfg.CAFile)
}

func main() {
	log.SetOutput(os.Stderr) // stdout принадлежит протоколу
	log.SetFlags(log.LstdFlags)
	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "-v") {
		os.Stdout.WriteString(serverName + " " + serverVersion + "\n")
		return
	}
	cfg := loadConfig()
	ts := newToolset(cfg)
	log.Print(startLine(cfg))
	serve(os.Stdin, os.Stdout, ts)
}

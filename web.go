package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"time"
)

//go:embed frontend/dist
var staticFiles embed.FS

func isValidProjectName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if filepath.Base(name) != name {
		return false
	}
	for _, c := range name {
		if c == '/' || c == '\\' || c == ':' || c == '*' || c == '?' || c == '"' || c == '<' || c == '>' || c == '|' {
			return false
		}
	}
	return true
}

func authCookieValue(pwd string) string {
	mac := hmac.New(sha256.New, []byte(pwd))
	mac.Write([]byte("smts_auth_v1"))
	return hex.EncodeToString(mac.Sum(nil))
}

func startWebServer(apiCfg *APIConfig, apiCfgPath string, cfg *Config, state *Progress, settings *ProjectSettings, skills []Skill, sessionsDir string, logger *LogBroadcaster, port string, progDir string, version string, authPwd string) {
	setPersonaDir(progDir)
	h := NewHandlers(apiCfg, apiCfgPath, logger, progDir, version, skills)

	// 启动时自动恢复上次选中的项目
	lastFile := filepath.Join(progDir, "last_project.txt")
	if data, err := os.ReadFile(lastFile); err == nil {
		if name := strings.TrimSpace(string(data)); name != "" {
			if err := h.switchProject(name); err != nil {
				logger.Error(fmt.Sprintf("无法自动加载上次项目 [%s]: %v", name, err))
			} else {
				cfg = h.cfg
				state = h.state
				settings = h.settings
			}
		}
	}

	mux := http.NewServeMux()

	// 登录端点（不需要验证）
	if authPwd != "" {
		mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "POST" {
				http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
				return
			}
			var req struct {
				Password string `json:"password"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, `{"error":"invalid"}`, http.StatusBadRequest)
				return
			}
			if subtle.ConstantTimeCompare([]byte(req.Password), []byte(authPwd)) != 1 {
				http.Error(w, `{"error":"wrong password"}`, http.StatusUnauthorized)
				return
			}
			http.SetCookie(w, &http.Cookie{
				Name:     "smts_auth",
				Value:    authCookieValue(authPwd),
				Path:     "/",
				MaxAge:   86400 * 30,
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
			})
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]bool{"ok": true})
		})
	}

	// Project management endpoints
	mux.HandleFunc("GET /api/projects", h.GetProjects)
	mux.HandleFunc("POST /api/projects", h.PostProject)
	mux.HandleFunc("GET /api/projects/current", h.GetProjectCurrent)
	mux.HandleFunc("POST /api/projects/select", h.PostProjectSelect)
	mux.HandleFunc("DELETE /api/projects/{name}", h.DeleteProject)

	// Version endpoint (global, always available)
	mux.HandleFunc("GET /api/version", h.GetVersion)

	// API config (global, always available)
	mux.HandleFunc("GET /api/config/api", h.GetAPIConfig)
	mux.HandleFunc("PUT /api/config/api", h.PutAPIConfig)
	mux.HandleFunc("POST /api/config/api/test", h.PostAPITest)

	// Project-scoped endpoints (require project selection)
	mux.HandleFunc("GET /api/config", h.GetConfig)
	mux.HandleFunc("PUT /api/config", h.PutConfig)
	mux.HandleFunc("GET /api/config/pending-changes", h.GetPendingConfigChanges)
	mux.HandleFunc("POST /api/config/apply-changes", h.PostApplyConfigChanges)
	mux.HandleFunc("DELETE /api/config/pending-changes", h.DeletePendingConfigChanges)
	mux.HandleFunc("GET /api/progress", h.GetProgress)
	mux.HandleFunc("DELETE /api/progress", h.DeleteProgress)
	mux.HandleFunc("GET /api/status", h.GetStatus)

	mux.HandleFunc("POST /api/outline/generate", h.PostOutlineGenerate)
	mux.HandleFunc("POST /api/outline/confirm", h.PostOutlineConfirm)
	mux.HandleFunc("POST /api/outline/revise", h.PostOutlineRevise)
	mux.HandleFunc("POST /api/outline/generate-continuation", h.PostOutlineGenerateContinuation)
	mux.HandleFunc("POST /api/outline/characters/confirm", h.PostOutlineCharactersConfirm)
	mux.HandleFunc("PUT /api/outline/{num}", h.PutChapterOutline)
	mux.HandleFunc("POST /api/declarations/search", h.PostDeclarationsSearch)
	mux.HandleFunc("POST /api/outline/manual", h.PostOutlineManual)
	mux.HandleFunc("POST /api/outline/chapters", h.PostOutlineChapters)
	mux.HandleFunc("POST /api/outline/parse", h.PostOutlineParse)

	mux.HandleFunc("POST /api/chapter/generate", h.PostChapterGenerate)
	mux.HandleFunc("GET /api/chapter/conflict", h.GetChapterConflict)
	mux.HandleFunc("POST /api/chapter/conflict-resolve", h.PostChapterConflictResolve)
	mux.HandleFunc("POST /api/foreshadows/outline-check", h.PostForeshadowOutlineCheck)
	mux.HandleFunc("POST /api/chapter/confirm", h.PostChapterConfirm)
	mux.HandleFunc("POST /api/chapter/edit", h.PostChapterEdit)
	mux.HandleFunc("POST /api/chapter/revise", h.PostChapterRevise)
	mux.HandleFunc("POST /api/chapter/revise/{num}", h.PostChapterReviseSpecific)
	mux.HandleFunc("POST /api/chapter/polish", h.PostChapterPolish)
	mux.HandleFunc("POST /api/chapters/smooth-transitions", h.PostChaptersSmoothTransitions)

	mux.HandleFunc("GET /api/postprocess", h.GetPostProcess)
	mux.HandleFunc("DELETE /api/postprocess", h.DeletePostProcess)
	mux.HandleFunc("PUT /api/postprocess/roadmap", h.PutPostProcessRoadmap)
	mux.HandleFunc("POST /api/postprocess/diagnose", h.PostPostProcessDiagnose)
	mux.HandleFunc("POST /api/postprocess/consistency", h.PostPostProcessConsistency)
	mux.HandleFunc("POST /api/postprocess/roadmap", h.PostPostProcessRoadmap)
	mux.HandleFunc("POST /api/postprocess/execute", h.PostPostProcessExecute)
	mux.HandleFunc("DELETE /api/chapter", h.DeleteChapter)
	mux.HandleFunc("DELETE /api/chapters/from/{num}", h.DeleteChaptersFrom)
	mux.HandleFunc("DELETE /api/outline", h.DeleteOutline)

	mux.HandleFunc("POST /api/task/stop", h.PostTaskStop)

	mux.HandleFunc("GET /api/autoconfirm", h.GetAutoConfirm)
	mux.HandleFunc("PUT /api/autoconfirm", h.PutAutoConfirm)

	// Mem0 记忆管理
	mux.HandleFunc("GET /api/memories/mem0", h.GetMem0Memories)
	mux.HandleFunc("POST /api/memories/mem0/import", h.PostMem0Import)
	mux.HandleFunc("POST /api/memories/mem0/merge", h.PostMem0Merge)
	mux.HandleFunc("GET /api/memories/mem0/entities", h.GetMem0Entities)
	mux.HandleFunc("GET /api/memories/mem0/stats", h.GetMem0Stats)
	mux.HandleFunc("DELETE /api/memories/mem0/{id}", h.DeleteMem0Memory)

	mux.HandleFunc("POST /api/settings/reconcile", h.PostSettingsReconcile)
	mux.HandleFunc("GET /api/settings", h.GetSettings)
	mux.HandleFunc("POST /api/settings/ai-generate", h.PostSettingsAIGenerate)
	mux.HandleFunc("POST /api/settings/polish", h.PostSettingsPolish)

	mux.HandleFunc("POST /api/characters", h.PostCharacter)
	mux.HandleFunc("PUT /api/characters/{id}", h.PutCharacter)
	mux.HandleFunc("DELETE /api/characters/{id}", h.DeleteCharacter)

	mux.HandleFunc("POST /api/worldview", h.PostWorldview)
	mux.HandleFunc("PUT /api/worldview/{id}", h.PutWorldview)
	mux.HandleFunc("DELETE /api/worldview/{id}", h.DeleteWorldview)

	mux.HandleFunc("POST /api/organizations", h.PostOrganization)
	mux.HandleFunc("PUT /api/organizations/{id}", h.PutOrganization)
	mux.HandleFunc("DELETE /api/organizations/{id}", h.DeleteOrganization)

	mux.HandleFunc("POST /api/relations", h.PostRelation)
	mux.HandleFunc("PUT /api/relations/{id}", h.PutRelation)
	mux.HandleFunc("DELETE /api/relations/{id}", h.DeleteRelation)

	mux.HandleFunc("GET /api/foreshadows", h.GetForeshadows)
	mux.HandleFunc("GET /api/foreshadows/roadmap", h.GetForeshadowsRoadmap)
	mux.HandleFunc("POST /api/foreshadows/suggest", h.PostForeshadowsSuggest)
	mux.HandleFunc("POST /api/foreshadows/confirm", h.PostForeshadowsConfirm)
	mux.HandleFunc("POST /api/foreshadows", h.PostForeshadow)
	mux.HandleFunc("PUT /api/foreshadows/{id}", h.PutForeshadow)
	mux.HandleFunc("DELETE /api/foreshadows/{id}", h.DeleteForeshadow)

	mux.HandleFunc("POST /api/continue/import", h.PostContinueImport)
	mux.HandleFunc("POST /api/continue/confirm", h.PostContinueConfirm)

	mux.HandleFunc("GET /api/skills", h.GetSkills)
	mux.HandleFunc("PUT /api/skills/{id}/toggle", h.PutSkillToggle)

	mux.HandleFunc("GET /api/chat/sessions", h.GetChatSessions)
	mux.HandleFunc("POST /api/chat/sessions", h.PostChatSession)
	mux.HandleFunc("GET /api/chat/sessions/{id}", h.GetChatSession)
	mux.HandleFunc("DELETE /api/chat/sessions/{id}", h.DeleteChatSession)
	mux.HandleFunc("POST /api/chat/sessions/{id}/messages", h.PostChatMessage)

	// 写作人格配置
	mux.HandleFunc("GET /api/persona", h.GetPersona)
	mux.HandleFunc("PUT /api/persona", h.PutPersona)

	// 黄金样章配置（可选的文风 Few-Shot 锚点）
	mux.HandleFunc("GET /api/style-sample", h.GetStyleSample)
	mux.HandleFunc("PUT /api/style-sample", h.PutStyleSample)

	mux.HandleFunc("GET /api/events", h.SSEHandler)

	// 登录页（内嵌HTML，不依赖前端打包）
	loginHTML := `<!DOCTYPE html>
<html lang="zh-CN">
<head><meta charset="UTF-8"><meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>SMTS · 登录</title>
<style>*{margin:0;padding:0;box-sizing:border-box}body{height:100vh;display:flex;align-items:center;justify-content:center;background:#1a1a2e;font-family:Inter,ui-sans-serif,sans-serif;color:#f0f0f5}.card{background:#232340;padding:2.5rem;border-radius:12px;box-shadow:0 8px 32px rgba(0,0,0,.4);width:340px;text-align:center}h1{font-size:1.2rem;margin-bottom:.3rem;color:#f0c040}p{font-size:.85rem;color:#888;margin-bottom:1.5rem}input{width:100%;padding:.65rem .85rem;background:#1a1a2e;border:1px solid #333;border-radius:8px;color:#f0f0f5;font-size:.95rem;margin-bottom:1rem;outline:none}input:focus{border-color:#f0c040;box-shadow:0 0 0 2px rgba(240,192,64,.2)}button{width:100%;padding:.65rem;background:#f0c040;color:#1a1a2e;border:none;border-radius:8px;font-size:.95rem;font-weight:600;cursor:pointer}button:hover{background:#e0b030}.error{color:#e74c3c;font-size:.8rem;margin-top:.5rem}</style>
</head><body>
<div class="card">
<h1>SMTS</h1>
<p>请输入访问密码</p>
<input type="password" id="pwd" placeholder="密码" onkeydown="if(event.key==='Enter')login()">
<button onclick="login()">进入</button>
<p id="err" class="error"></p>
</div>
<script>
async function login(){const p=document.getElementById('pwd').value;try{const r=await fetch('/api/login',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({password:p})});if(r.ok){location.reload()}else{document.getElementById('err').textContent='密码错误'}}catch(e){document.getElementById('err').textContent='请求失败'}}
</script>
</body></html>`

	staticFS, err := fs.Sub(staticFiles, "frontend/dist")
	if err != nil {
		log.Fatalf("嵌入静态文件失败: %v", err)
	}

	fileServer := http.FileServer(http.FS(staticFS))

	var hd http.Handler = mux
	if authPwd != "" {
		expectedToken := authCookieValue(authPwd)
		hd = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// 仅登录端点无需验证（SSE 同样受 Cookie 保护，浏览器同源 EventSource 自动携带）
			if r.URL.Path == "/api/login" {
				mux.ServeHTTP(w, r)
				return
			}
			cookie, err := r.Cookie("smts_auth")
			if err != nil || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(expectedToken)) != 1 {
				if strings.HasPrefix(r.URL.Path, "/api/") {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusUnauthorized)
					w.Write([]byte(`{"error":"unauthorized"}`))
					return
				}
				// 静态页返回登录页
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Write([]byte(loginHTML))
				return
			}
			mux.ServeHTTP(w, r)
		})
	}

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		r = r.WithContext(ctx)

		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			data, err := staticFiles.ReadFile("frontend/dist/index.html")
			if err != nil {
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
				return
			}
			w.Write(data)
			return
		}
		fileServer.ServeHTTP(w, r)
	})

	handler := recoveryMiddleware(corsMiddleware(loggingMiddleware(hd)))

	srv := &http.Server{
		Addr:         port,
		Handler:      handler,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 0,
		IdleTimeout:  120 * time.Second,
	}

	fmt.Printf(" [系统] AI 小说生成器 Web UI 启动中...\n")
	fmt.Printf(" [系统] 访问地址: http://localhost%s\n", port)
	fmt.Printf(" [系统] 程序目录: %s\n", progDir)
	fmt.Printf(" [系统] 项目目录: %s\n", filepath.Join(progDir, "storys"))

	go openBrowser(fmt.Sprintf("http://localhost%s", port))

	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, " [错误] 服务器启动失败: %v\n", err)
		os.Exit(1)
	}
}

// Project management handlers

func (h *Handlers) GetProjects(w http.ResponseWriter, r *http.Request) {
	storysDir := h.storysDir()
	entries, err := os.ReadDir(storysDir)
	if err != nil {
		h.writeJSON(w, http.StatusOK, []map[string]string{})
		return
	}

	projects := make([]map[string]string, 0)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		projectDir := filepath.Join(storysDir, name)

		// Get progress info if available
		phase := ""
		title := ""
		progressPath := filepath.Join(projectDir, "progress.json")
		if data, err := os.ReadFile(progressPath); err == nil {
			var p Progress
			if json.Unmarshal(data, &p) == nil {
				phase = p.Phase
				title = p.Title
			}
		}

		// Project language: read config.json's "language" field; default zh for old projects.
		lang := LangZH
		if data, err := os.ReadFile(filepath.Join(projectDir, "config.json")); err == nil {
			var probe struct {
				Language string `json:"language"`
			}
			if json.Unmarshal(data, &probe) == nil && probe.Language != "" {
				lang = NormalizeLanguage(probe.Language)
			}
		}

		info := map[string]string{
			"name":     name,
			"phase":    phase,
			"title":    title,
			"language": lang,
		}

		// Get mod time for sorting
		if stat, err := os.Stat(projectDir); err == nil {
			info["updated_at"] = stat.ModTime().Format(time.RFC3339)
		}

		projects = append(projects, info)
	}

	// Sort by updated_at descending
	sort.Slice(projects, func(i, j int) bool {
		return projects[i]["updated_at"] > projects[j]["updated_at"]
	})

	h.writeJSON(w, http.StatusOK, projects)
}

func (h *Handlers) PostProject(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string `json:"name"`
		Language string `json:"language"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Name) == "" {
		h.writeErrorReq(w, r, http.StatusBadRequest, "missing_project_name")
		return
	}

	name := strings.TrimSpace(req.Name)
	lang := NormalizeLanguage(req.Language)

	if !isValidProjectName(name) {
		h.writeErrorReq(w, r, http.StatusBadRequest, "project_name_invalid_chars")
		return
	}

	projectDir := filepath.Join(h.storysDir(), name)
	if _, err := os.Stat(projectDir); err == nil {
		h.writeErrorReq(w, r, http.StatusConflict, "project_exists")
		return
	}

	if err := os.MkdirAll(projectDir, 0755); err != nil {
		h.writeErrorReq(w, r, http.StatusInternalServerError, "create_project_dir_failed", err.Error())
		return
	}

	sessionsDir := filepath.Join(projectDir, "sessions")
	os.MkdirAll(sessionsDir, 0755)

	cfg := DefaultConfigForLang(lang)
	if err := saveConfig(filepath.Join(projectDir, "config.json"), cfg); err != nil {
		h.writeErrorReq(w, r, http.StatusInternalServerError, "init_project_config_failed", err.Error())
		return
	}

	h.logger.InfoKey("log.project_created", name)
	h.writeJSON(w, http.StatusOK, map[string]string{"name": name, "language": lang})
}

func (h *Handlers) GetProjectCurrent(w http.ResponseWriter, r *http.Request) {
	h.projectMu.RLock()
	defer h.projectMu.RUnlock()
	resp := map[string]string{"name": h.projectName}
	if h.projectName != "" && h.cfg != nil {
		resp["language"] = NormalizeLanguage(h.cfg.Language)
	}
	h.writeJSON(w, http.StatusOK, resp)
}

func (h *Handlers) PostProjectSelect(w http.ResponseWriter, r *http.Request) {
	if h.isTaskRunning() {
		h.writeErrorReq(w, r, http.StatusConflict, "task_running_wait")
		return
	}

	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		h.writeErrorReq(w, r, http.StatusBadRequest, "missing_project_name")
		return
	}

	if err := h.switchProject(req.Name); err != nil {
		h.writeErrorReq(w, r, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	h.writeJSON(w, http.StatusOK, map[string]string{"name": h.projectName})
}

func (h *Handlers) DeleteProject(w http.ResponseWriter, r *http.Request) {
	if h.isTaskRunning() {
		h.writeErrorReq(w, r, http.StatusConflict, "delete_project_locked")
		return
	}

	name := r.PathValue("name")
	if !isValidProjectName(name) {
		h.writeErrorReq(w, r, http.StatusBadRequest, "project_name_invalid_chars")
		return
	}

	h.projectMu.RLock()
	currentProject := h.projectName
	h.projectMu.RUnlock()

	if name == currentProject {
		h.writeErrorReq(w, r, http.StatusConflict, "cannot_delete_current_project")
		return
	}

	projectDir := filepath.Join(h.storysDir(), name)
	if _, err := os.Stat(projectDir); os.IsNotExist(err) {
		h.writeErrorReq(w, r, http.StatusNotFound, "project_not_found")
		return
	}

	if err := os.RemoveAll(projectDir); err != nil {
		h.writeErrorReq(w, r, http.StatusInternalServerError, "delete_project_failed", err.Error())
		return
	}

	h.logger.InfoKey("log.project_deleted", name)
	h.writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == "OPTIONS" {
			w.WriteHeader(http.StatusOK)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/events" {
			start := time.Now()
			next.ServeHTTP(w, r)
			log.Printf(" %s %s (%v)", r.Method, r.URL.Path, time.Since(start))
		} else {
			next.ServeHTTP(w, r)
		}
	})
}

func recoveryMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if err := recover(); err != nil {
				log.Printf("[PANIC] %s %s: %v\n%s", r.Method, r.URL.Path, err, debug.Stack())
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func openBrowser(url string) {
	time.Sleep(500 * time.Millisecond)
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	cmd.Start()
}

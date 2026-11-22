package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"github.com/SatoriTours/kaiwu/server/internal/aiconfig"
	"github.com/SatoriTours/kaiwu/server/internal/executionenv"
	"github.com/SatoriTours/kaiwu/server/internal/gitops"
	"github.com/SatoriTours/kaiwu/server/internal/pimodel"
	"github.com/SatoriTours/kaiwu/server/internal/pirpc"
	"github.com/SatoriTours/kaiwu/server/internal/projectstorage"
	"github.com/SatoriTours/kaiwu/server/internal/workbench"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Config struct {
	Program, DataDir, PiAgentDir string
	LifecycleHelper              string
	LifecycleRuntimeMax          time.Duration
	lifecycleTrace               func(executionenv.Identity)
	lifecycleBeforeGrant         func()
	lifecycleStopUnit            func(context.Context, executionenv.CgroupBinding) error
	Connections                  *pimodel.Connections
	BaseArgs, ExtraEnv           []string
	// Remote is the read-only manual-review remote runner. It is assembled
	// independently of automated delivery and never enables it.
	Remote *gitops.RemoteRunner
}

// Match the current Web UI (lang="zh-CN"), including restored conversations.
const replyLanguageInstructions = `
开悟系统语言为简体中文（zh-CN）。所有面向用户的回复必须使用简体中文，包括普通对话、开发过程更新、问题、阻塞说明、最终结果，以及 <kaiwu-report> 中 summary、plan、results、checks.title、blockers、next、question 的自然语言内容。历史回复或工具输出为英文，不改变回复语言。代码、命令、路径、标识符、产品名、必要的原文引用保持原样；报告 JSON 字段名、stage/claim 枚举值及 toolId 必须保持协议规定的原值，不要翻译。
`

// Repeat presentation requirements with each explicit user turn so a warm or
// restored session does not drift back to the language of its earlier history.
const replyTurnInstructions = `

<kaiwu-reply-requirements>
本轮所有面向用户的内容使用简体中文，包括过程更新、摘要、问题、最终回复和结构化报告的自然语言字段；不要沿用历史英文叙述。代码、命令、路径、标识符及必要原文引用保留原样。
使用简短的 Markdown 段落；并列事项用列表，代码与命令用代码块，不把多个事项挤成一长行。真实可访问的 URL 单独一行，以 [查看效果](实际URL) 等明确文字提供可点击链接；保留完整协议、主机、端口和路径，不编造或改写地址，不把未验证的访问描述为已验证。
网页或 HTTP 任务完成时，不能只说“已完成”或“通过实测”：最终回复及报告 results 必须交代访问方式。有实际 URL 时返回完整可点击链接，并区分服务器本机与用户设备能否访问；127.0.0.1/localhost 不代表用户手机可访问。只有临时测试地址、服务已停止或尚未部署时，明确说明状态，不能把它当作可用交付地址。使用开悟受控预览时说明“查看结果 → 启动预览／打开网页”；预览 URL 由开悟生成，不猜测端口、不自行启动常驻服务。不以本要求扩大联网、部署或启动授权。
</kaiwu-reply-requirements>`

const taskPreviewInstructions = `
如果任务适合网页或 HTTP 效果验收，请在当前任务 worktree 根目录生成 kaiwu-preview.json：{"version":1,"command":["实际程序","参数","--host","127.0.0.1","--port","{port}"],"path":"/"}。command 是直接执行的 argv，不经 shell，至少一项使用 {port}，服务必须仅监听 127.0.0.1。使用项目实际可执行命令，不编造服务。此配置只声明预览，禁止自行启动常驻预览进程；用户点击“启动预览”后由开悟分配端口并启动。预览支持 GET/HEAD 和相对资源，不支持 WebSocket/HMR、应用登录或跨源资源。CLI/库等非网页任务不强造 manifest，请提供真实运行结果、使用说明和验证情况。

纯静态网页优先声明 {"version":2,"kind":"static","root":".","entry":"index.html","path":"/"}（root/entry 按实际产物填写），由开悟提供受控访问入口，不需要另起常驻 HTTP 服务。完成回复必须说明该入口；未启动的动态预览不能声称已有可访问 URL。

需要在结果面板提供可下载文件时，用 version 2 显式声明，只声明普通文件；不要指望系统扫描或猜测路径：{"version":2,"kind":"static","root":".","entry":"index.html","path":"/","artifacts":[{"path":"reports/summary.pdf","name":"总结报告.pdf","type":"application/pdf"}]}。仅文件产物（没有网页）用 {"version":2,"kind":"files","artifacts":[...]}，此时不能写 entry。artifacts 最多 16 项，path 是 worktree 内的相对路径，name 是单文件名（可中文和空格），type 只能取 .pdf/.zip/.gz/.txt/.csv/.md/.json/.png/.jpg/.jpeg/.html 对应的标准类型或省略。限 32MiB；隐藏目录、私密文件、符号链接和目录不会被下载。下载只能作为附件保存，不会被当作工作台页面打开。
`

func (m *Manager) launch(c workbench.Conversation) (pirpc.LaunchSpec, error) {
	if c.Profile.CredentialSource == "server_pi" && (strings.TrimSpace(c.Profile.Provider) == "" || strings.TrimSpace(c.Profile.Model) == "") {
		return pirpc.LaunchSpec{}, errors.New("server_pi requires a selected provider and model")
	}
	root, err := m.sessionRoot(c)
	if err != nil {
		return pirpc.LaunchSpec{}, err
	}
	for _, dir := range []string{root, filepath.Join(root, "home"), filepath.Join(root, "agent")} {
		if e := projectstorage.EnsureDir(dir); e != nil {
			return pirpc.LaunchSpec{}, e
		}
	}
	if c.Profile.CredentialSource == "server_pi" {
		prepare := pimodel.Prepare
		if m.cfg.Connections != nil {
			prepare = m.cfg.Connections.Prepare
			if c.PendingProfile != nil {
				prepare = m.cfg.Connections.AddProvider
			}
		}
		if err := prepare(m.cfg.PiAgentDir, filepath.Join(root, "agent"), c.Profile.Provider); err != nil {
			return pirpc.LaunchSpec{}, err
		}
	}
	dir, tools, prompt := root, "read,grep,find,ls", "项目绝对路径为 "+m.store.Snapshot().Projects[c.ProjectID].Path+"。仅可用只读工具访问该项目；当前工作目录是会话私有目录。"
	_, x, development := executionFor(m.store.Snapshot(), c.ID)
	if development {
		if x.Workspace == "" || !pirpc.ProcessGroupsSupported() {
			return pirpc.LaunchSpec{}, errors.New("development workspace unavailable")
		}
		dir, tools = x.Workspace, "read,write,edit,bash,grep,find,ls"
		prompt = "当前任务的独立工作区是 " + dir + "。在此完成任务并说明修改及实际验证；不要自动提交、合并、推送或删除工作区。原项目目录为 " + m.store.Snapshot().Projects[c.ProjectID].Path + "，请保留其内容。"
		prompt += taskPreviewInstructions
	}
	var skillArgs []string
	if c.ConfigSnapshot != nil {
		layout, err := m.projectLayout(c.ProjectID)
		if err != nil {
			return pirpc.LaunchSpec{}, err
		}
		if err := aiconfig.Freeze(layout.Snapshots, c.ID, *c.ConfigSnapshot); err != nil {
			return pirpc.LaunchSpec{}, err
		}
		prompt += "\n项目方案规则（不授予额外工具、凭据或执行权限）：\n" + strings.Join(c.ConfigSnapshot.Rules, "\n\n")
		for _, skill := range c.ConfigSnapshot.Skills {
			skillArgs = append(skillArgs, "--skill", filepath.Join(layout.Snapshots, c.ID+".skills", skill, "SKILL.md"))
		}
	}
	args := append([]string{}, m.cfg.BaseArgs...)
	args = append(args, "--mode", "rpc", "--session-dir", root, "--name", "开悟独立对话", "--tools", tools, "--no-extensions", "--no-mcp", "--no-skills", "--no-prompt-templates", "--no-themes", "--no-context-files", "--no-approve", "--offline", "--append-system-prompt", prompt+workbench.ReportInstructions+workbench.InteractionInstructions+replyLanguageInstructions+replyTurnInstructions)
	args = append(args, skillArgs...)
	if c.SessionFile != "" && (hasHistory(c) || fileExists(c.SessionFile)) {
		if e := m.validateSession(c, c.SessionFile); e != nil {
			return pirpc.LaunchSpec{}, e
		}
		args = append(args, "--session", c.SessionFile)
	} else {
		if hasHistory(c) {
			return pirpc.LaunchSpec{}, errors.New("original session file is missing")
		}
		args = append(args, "--session-id", c.SessionID)
	}
	if c.Profile.Model != "" {
		args = append(args, "--provider", c.Profile.Provider, "--model", c.Profile.Model)
	}
	if c.Profile.Thinking != "" {
		args = append(args, "--thinking", c.Profile.Thinking)
	}
	env := pimodel.Environment(filepath.Join(root, "home"), filepath.Join(root, "agent"))
	env = append(env, m.cfg.ExtraEnv...)
	project := m.store.Snapshot().Projects[c.ProjectID]
	if project.StorageMode == "managed" {
		layout, err := m.projectLayout(c.ProjectID)
		if err != nil {
			return pirpc.LaunchSpec{}, err
		}
		tmp := filepath.Join(layout.Tmp, c.ID)
		if err := projectstorage.EnsureDir(tmp); err != nil {
			return pirpc.LaunchSpec{}, err
		}
		filtered := make([]string, 0, len(env))
		for _, entry := range env {
			key, _, _ := strings.Cut(entry, "=")
			if strings.HasSuffix(key, "_API_KEY") || key == "TMPDIR" || key == "TMP" || key == "TEMP" {
				continue
			}
			filtered = append(filtered, entry)
		}
		env = append(filtered, "TMPDIR="+tmp, "TMP="+tmp, "TEMP="+tmp)
	}
	return pirpc.LaunchSpec{Program: m.cfg.Program, Args: args, Dir: dir, Env: env, OwnProcessGroup: development}, nil
}

func hasHistory(c workbench.Conversation) bool {
	for _, message := range c.Messages {
		if message.Delivery != "pending" && message.Delivery != "failed" && message.Delivery != "not_sent" {
			return true
		}
	}
	return false
}
func fileExists(file string) bool { _, e := os.Lstat(file); return e == nil || !os.IsNotExist(e) }
func (m *Manager) validateLocation(c workbench.Conversation, file string) error {
	location, e := m.sessionRoot(c)
	if e != nil {
		return e
	}
	root, e := filepath.EvalSymlinks(location)
	if e != nil {
		return e
	}
	parent, e := filepath.EvalSymlinks(filepath.Dir(file))
	if e != nil {
		return e
	}
	if !filepath.IsAbs(file) || parent != root || filepath.Ext(file) != ".jsonl" {
		return errors.New("session path outside private directory")
	}
	return nil
}

// pi itself creates a new session for missing/empty --session files. Fail closed.
func (m *Manager) validateSession(c workbench.Conversation, file string) error {
	location, e := m.sessionRoot(c)
	if e != nil {
		return e
	}
	root, e := filepath.EvalSymlinks(location)
	if e != nil {
		return e
	}
	canonical, e := filepath.EvalSymlinks(file)
	if e != nil {
		return e
	}
	rel, e := filepath.Rel(root, canonical)
	if e != nil || !filepath.IsAbs(file) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("session outside private directory")
	}
	f, e := os.Open(canonical)
	if e != nil {
		return e
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	if !scanner.Scan() {
		return errors.New("session header missing")
	}
	var header struct {
		Type, ID string
		Version  int
	}
	if json.Unmarshal(scanner.Bytes(), &header) != nil || header.Type != "session" || header.ID != c.SessionID || header.Version != 3 {
		return errors.New("original session header mismatch")
	}
	return nil
}

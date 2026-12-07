package app

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/Ciao1019/ArcMD/internal/agent"
	"github.com/Ciao1019/ArcMD/internal/agentmcp"
	"github.com/Ciao1019/ArcMD/internal/cliinstall"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/egoist/mygo/ui"
)

// settingsAI is the model the questions go to, in the order it is set
// up: the service's address (typed, or filled from a preset), its API key,
// kept in the local credential store, then the model, chosen from the
// list the service gives when asked, or typed.
func (a *App) settingsAI(c *ui.Context, pal settingsLook) {
	settingsLead(c, pal, fmt.Sprintf(i18n.T("在问答面板（%s）里向当前空间提问。模型会搜索、阅读空间里的文档后回答并标出出处，不建立向量索引。"), a.keyLabel("ask")))
	ai := &a.prefs.AI
	if ai.BaseURL == "" && ai.Provider != agent.Custom {
		ai.BaseURL = aiPreset(ai.Provider).BaseURL
	}
	a.dropStaleModels()
	sep := func() { settingsDivider(c, pal) }
	row := func(key, label, note string, control func()) {
		ui.Column(c.Key(key)).Padding(14, 0).Gap(8).Children(func() {
			ui.Column(c).Gap(2.5).Children(func() {
				ui.Text(c, label).FontSize(13.5).FontWeight(500).TextColor(pal.text)
				if note != "" {
					ui.Text(c, note).FontSize(12).LineHeight(1.45).TextColor(pal.muted)
				}
			})
			ui.Row(c).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(control)
		})
	}
	row("address", "Base URL", i18n.T("模型服务的 API 根地址"), func() {
		before := ai.BaseURL
		settingsInputStyle(a.textInput(c.Key("field"), &ai.BaseURL), pal).Grow(1).MinWidth(0).
			Placeholder("https://api.example.com/v1").Label(i18n.T("服务地址"))
		if ai.BaseURL != before {
			ai.Provider = agent.Custom
			for _, p := range agent.Presets {
				if p.BaseURL != "" && strings.TrimSpace(ai.BaseURL) == p.BaseURL {
					ai.Provider = p.ID
				}
			}
			a.savePrefs()
		}
		a.settingsMenuBtn(c, pal, "presets", i18n.T("常用服务"), func(m *ui.Menu) {
			for _, p := range agent.Presets {
				if p.BaseURL == "" {
					continue
				}
				if menuChoiceItem(m, p.Name, ai.Provider == p.ID).Chosen() {
					ai.Provider, ai.BaseURL = p.ID, p.BaseURL
					a.savePrefs()
				}
			}
		})
	})
	sep()
	settings := a.qaSettings()
	local := agent.IsLocal(settings.BaseURL)
	row("key", "API Key", i18n.T("保存在本机配置目录"), func() {
		switch {
		case a.qa.key != "":
			ui.Row(c).Grow(1).MinWidth(0).Gap(7).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(6.5, 6.5).Radius(3.5).Background(pal.okDot).Shrink(0)
				ui.Text(c, i18n.T("已保存")+" ••••"+lastRunes(a.qa.key, 4)).FontSize(12.5).TextColor(pal.muted).NoWrap()
			})
			if settingsBtn(c, pal, "remove", i18n.T("移除"), sbtnDanger, false).Clicked() {
				a.removeAIKey()
			}
		default:
			placeholder := i18n.T("粘贴 API Key")
			if local {
				placeholder = i18n.T("本机服务可以不填")
			}
			in := settingsInputStyle(a.glassInput(c, ui.TextInput(c.Key("field"), &a.qa.keyInput).Password()), pal).Grow(1).MinWidth(0).
				Placeholder(placeholder).Label(i18n.T("粘贴 API Key"))
			if in.Submitted() {
				a.saveAIKey()
			}
			if settingsBtn(c, pal, "save", i18n.T("保存"), sbtnPrimary, strings.TrimSpace(a.qa.keyInput) == "").Clicked() {
				a.saveAIKey()
			}
		}
	})
	sep()
	row("model", i18n.T("模型名称"), a.modelsNote(), func() {
		before := ai.Model
		if len(a.qa.models) > 0 && !a.qa.manualModel {
			options := a.qa.models
			if ai.Model != "" && !slices.Contains(options, ai.Model) {
				options = append([]string{ai.Model}, options...)
			}
			ui.Combobox(c.Key("choice"), &ai.Model, options).Height(32).Radius(8.5).Grow(1).MinWidth(0).
				Placeholder(i18n.T("选择模型")).Label(i18n.T("选择模型"))
		} else {
			placeholder := aiPreset(ai.Provider).Example
			if placeholder == "" {
				placeholder = i18n.T("模型名称")
			}
			settingsInputStyle(a.textInput(c.Key("field"), &ai.Model), pal).Grow(1).MinWidth(0).
				Placeholder(placeholder).Label(i18n.T("输入模型名称"))
		}
		if ai.Model != before {
			a.savePrefs()
		}
		if len(a.qa.models) > 0 {
			label := i18n.T("手动输入")
			if a.qa.manualModel {
				label = i18n.T("从列表选择")
			}
			if settingsBtn(c, pal, "manual", label, sbtnSecondary, false).Clicked() {
				a.qa.manualModel = !a.qa.manualModel
			}
		}
		label := i18n.T("获取模型")
		if a.qa.modelsBusy {
			label = i18n.T("获取中…")
		}
		if settingsBtn(c, pal, "fetch", label, sbtnSecondary, a.qa.modelsBusy || a.modelListSettings().CheckService() != nil).
			Tooltip(i18n.T("从服务拉取可用的模型列表")).Clicked() {
			a.fetchModels()
		}
	})
	sep()
	protocols := []string{"", agent.ProtocolChat, agent.ProtocolResponses}
	names := []string{i18n.T("自动选择"), "Chat Completions", "Responses"}
	effective := names[slices.Index(protocols, settings.EffectiveProtocol())]
	row("protocol", i18n.T("接口协议"), fmt.Sprintf(i18n.T("当前使用 %s，流式输出"), effective), func() {
		at := max(0, slices.Index(protocols, ai.Protocol))
		before := at
		settingsSegmented(c, pal, "choice", i18n.T("接口协议"), &at, names...)
		if at != before {
			ai.Protocol = protocols[at]
			a.savePrefs()
		}
	})
	sep()
	writePolicy := ai.EffectiveWritePolicy()
	policyLabel := i18n.T("写入前询问")
	policyNote := i18n.T("修改、新建、整理或向文章插入内容前先弹出确认卡，避免助手擅自改动文档")
	if writePolicy == prefs.AIWriteAuto {
		policyLabel = i18n.T("自动写入（仅危险操作确认）")
		policyNote = i18n.T("常规写入自动执行；覆盖已有文件、全量替换正文、删除与恢复历史仍需确认")
	}
	row("write-policy", i18n.T("文档写入权限"), policyNote, func() {
		a.settingsMenuBtn(c, pal, "policy", policyLabel, func(m *ui.Menu) {
			if menuChoiceItem(m, i18n.T("写入前询问"), writePolicy == prefs.AIWriteAsk).Chosen() {
				ai.WritePolicy = prefs.AIWriteAsk
				a.savePrefs()
			}
			if menuChoiceItem(m, i18n.T("自动写入（仅危险操作确认）"), writePolicy == prefs.AIWriteAuto).Chosen() {
				ai.WritePolicy = prefs.AIWriteAuto
				a.savePrefs()
			}
		})
	})

	if err := a.qa.modelsErr; err != nil {
		ui.Text(c.Key("models-error"), i18n.T("获取模型列表失败：")+qaErrorText(err)).FontSize(12).TextColor(pal.errInk).Padding(4, 0).Selectable()
	}
	settingsCallout(c, pal, "ai-privacy", iconLock, i18n.T("提问时，问题和模型读到的文档片段会发送给上面的服务；服务地址须为 https（本机服务除外）。ArcMD 不会把文档发到别处。"))
	a.settingsLocalAgents(c, pal, sep, row)
	a.settingsWebClipper(c, pal, sep, row)
}

func (a *App) agentCommandPath() string {
	if !a.agentSkillsChecked || a.agentBinCmd == "" {
		a.agentBinCmd = agentmcp.ResolveBinaryCommand()
	}
	return a.agentBinCmd
}

func (a *App) resolveAgentHomeDir() (string, error) {
	if a.agentHomeDir != "" {
		return a.agentHomeDir, nil
	}
	return os.UserHomeDir()
}

func (a *App) refreshAgentSkillsCache() {
	home, _ := a.resolveAgentHomeDir()
	a.agentSkillTargets = agentmcp.DetectSkillTargets(home)
	a.agentBinCmd = agentmcp.ResolveBinaryCommand()
	a.agentSkillsChecked = true
	a.refreshCLIStatus()
}

type cliInstallHooks struct {
	status    func(cliinstall.Options) cliinstall.StatusInfo
	install   func(string, cliinstall.Options) (cliinstall.StatusInfo, error)
	uninstall func(cliinstall.Options) (cliinstall.StatusInfo, error)
	opts      func() cliinstall.Options
	binPath   func() string
}

type cliInstallUIState struct {
	checked bool
	busy    bool
	status  cliinstall.StatusInfo
	hooks   *cliInstallHooks
}

var (
	cliStatesMu sync.Mutex
	cliStates   = map[*App]*cliInstallUIState{}
)

func (a *App) cliState() *cliInstallUIState {
	cliStatesMu.Lock()
	defer cliStatesMu.Unlock()
	st := cliStates[a]
	if st == nil {
		st = &cliInstallUIState{}
		cliStates[a] = st
	}
	return st
}

func (a *App) setCLIInstallHooks(h *cliInstallHooks) {
	st := a.cliState()
	st.hooks = h
	st.checked = false
}

func (a *App) clearCLIState() {
	cliStatesMu.Lock()
	delete(cliStates, a)
	cliStatesMu.Unlock()
}

func (a *App) cliOptions() cliinstall.Options {
	if h := a.cliState().hooks; h != nil && h.opts != nil {
		return h.opts()
	}
	home, _ := a.resolveAgentHomeDir()
	return cliinstall.Options{HomeDir: home}
}

func (a *App) cliBinaryPath() string {
	if h := a.cliState().hooks; h != nil && h.binPath != nil {
		return h.binPath()
	}
	return ""
}

func (a *App) cliStatusFn() func(cliinstall.Options) cliinstall.StatusInfo {
	if h := a.cliState().hooks; h != nil && h.status != nil {
		return h.status
	}
	return cliinstall.Status
}

func (a *App) cliInstallFn() func(string, cliinstall.Options) (cliinstall.StatusInfo, error) {
	if h := a.cliState().hooks; h != nil && h.install != nil {
		return h.install
	}
	return cliinstall.Install
}

func (a *App) cliUninstallFn() func(cliinstall.Options) (cliinstall.StatusInfo, error) {
	if h := a.cliState().hooks; h != nil && h.uninstall != nil {
		return h.uninstall
	}
	return cliinstall.Uninstall
}

func (a *App) refreshCLIStatus() {
	cs := a.cliState()
	opts := a.cliOptions()
	statusFn := a.cliStatusFn()
	if a.win == nil {
		cs.status = statusFn(opts)
		cs.checked = true
		return
	}
	cs.checked = true
	win := a.win
	go func() {
		info := statusFn(opts)
		win.Update(func() {
			cs.status = info
		})
	}()
}

func (a *App) installCLIAction() {
	cs := a.cliState()
	if cs.busy {
		return
	}
	opts := a.cliOptions()
	binPath := a.cliBinaryPath()
	installFn := a.cliInstallFn()

	finish := func(info cliinstall.StatusInfo, err error) {
		cs.busy = false
		if err != nil {
			a.notify("注册 arcmd CLI 失败。%v", err)
			return
		}
		cs.status = info
		cs.checked = true
		if info.NeedsRestart {
			a.notify("已注册 arcmd 到 %s，新开终端后生效。", shortPath(info.LinkPath))
			return
		}
		a.notify("已注册 arcmd 到 %s。", shortPath(info.LinkPath))
	}

	if a.win == nil {
		info, err := installFn(binPath, opts)
		finish(info, err)
		return
	}
	cs.busy = true
	win := a.win
	go func() {
		info, err := installFn(binPath, opts)
		win.Update(func() { finish(info, err) })
	}()
}

func (a *App) uninstallCLIAction() {
	cs := a.cliState()
	if cs.busy {
		return
	}
	opts := a.cliOptions()
	uninstallFn := a.cliUninstallFn()

	finish := func(info cliinstall.StatusInfo, err error) {
		cs.busy = false
		if err != nil {
			a.notify("取消注册 arcmd CLI 失败。%v", err)
			return
		}
		cs.status = info
		cs.checked = true
		a.notify("已取消注册 arcmd CLI。")
	}

	if a.win == nil {
		info, err := uninstallFn(opts)
		finish(info, err)
		return
	}
	cs.busy = true
	win := a.win
	go func() {
		info, err := uninstallFn(opts)
		win.Update(func() { finish(info, err) })
	}()
}

func (a *App) cliCopyCommand(st cliinstall.StatusInfo) string {
	if st.Installed || st.InPATH {
		return "arcmd help"
	}
	binCmd := strings.TrimSpace(a.agentCommandPath())
	if binCmd == "" || binCmd == "arcmd" {
		return "arcmd help"
	}
	if strings.ContainsAny(binCmd, " \t") {
		return `"` + binCmd + `" help`
	}
	return binCmd + " help"
}

func (a *App) settingsCLIRow(c *ui.Context, pal settingsLook) {
	cs := a.cliState()
	if !cs.checked {
		a.refreshCLIStatus()
	}
	st := cs.status

	pillKind := statusWarn
	pillText := i18n.T("未注册")
	cliNote := i18n.T("将 arcmd 注册到系统 PATH，便于在终端或本机 Agent 中直接调用")
	switch {
	case st.Installed && st.InPATH:
		pillKind = statusOK
		pillText = i18n.T("已注册")
		cliNote = fmt.Sprintf(i18n.T("可在终端直接运行 arcmd（%s）"), shortPath(st.LinkPath))
	case st.Installed && !st.InPATH && st.NeedsRestart:
		pillKind = statusWarn
		pillText = i18n.T("需重启终端")
		cliNote = fmt.Sprintf(i18n.T("已写入 %s，新开终端窗口后即可直接运行 arcmd"), shortPath(st.LinkPath))
	case st.Installed && !st.InPATH:
		pillKind = statusWarn
		pillText = i18n.T("未在 PATH 中")
		cliNote = fmt.Sprintf(i18n.T("已注册到 %s，但该目录尚未加入当前 PATH"), shortPath(st.LinkPath))
	case !st.Installed && st.InPATH:
		pillKind = statusOK
		pillText = i18n.T("PATH 中可用")
		cliNote = fmt.Sprintf(i18n.T("当前 PATH 中已有外部管理的 arcmd（%s）"), shortPath(st.LinkPath))
	}

	ui.Column(c.Key("agent-cli")).Padding(14, 0).Gap(8).Children(func() {
		ui.Column(c).Gap(3).Children(func() {
			ui.Row(c).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, i18n.T("命令行工具 (arcmd)")).FontSize(13.5).FontWeight(500).TextColor(pal.text)
				settingsStatusPill(c, pal, "cli-status-pill", pillKind, pillText)
			})
			ui.Text(c, cliNote).FontSize(12).LineHeight(1.45).TextColor(pal.muted)
		})
		ui.Row(c).MinWidth(0).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			regLabel := i18n.T("注册到 PATH")
			regVariant := sbtnPrimary
			if st.Installed {
				regLabel = i18n.T("重新注册")
				regVariant = sbtnSecondary
			}
			if cs.busy {
				regLabel = i18n.T("处理中…")
			}
			if settingsBtn(c, pal, "register-cli", regLabel, regVariant, cs.busy).Clicked() {
				a.installCLIAction()
			}
			if st.Installed {
				if settingsBtn(c, pal, "unregister-cli", i18n.T("取消注册"), sbtnDanger, cs.busy).Clicked() {
					a.uninstallCLIAction()
				}
			}
			if settingsBtn(c, pal, "copy-cli-cmd", i18n.T("复制命令"), sbtnSecondary, false).Clicked() {
				c.WriteClipboard(a.cliCopyCommand(st))
				a.notify("已复制 CLI 命令。")
			}
		})
	})
}

func (a *App) installAgentSkillsAction() {
	h, err := a.resolveAgentHomeDir()
	if err != nil {
		a.notify("读取主目录失败。%v", err)
		return
	}
	paths, instErr := agentmcp.InstallSkills(h, agentmcp.ResolveBinaryCommand())
	if instErr != nil {
		a.notify("安装 Skill 失败。%v", instErr)
		return
	}
	a.refreshAgentSkillsCache()
	a.notify("已安装 ArcMD Skill 到 %d 个 Agent 目录。", len(paths))
}

func (a *App) settingsLocalAgents(c *ui.Context, pal settingsLook, sep func(), row func(key, label, note string, control func())) {
	settingsSection(c, pal, i18n.T("本地 Agent 接入"), i18n.T("允许 Claude Code、Codex、Cursor、Antigravity 等本机 Agent 通过 CLI 或 MCP 操作空间、富文本文档、手绘白板与多维数据库。"))
	if !a.agentSkillsChecked {
		a.refreshAgentSkillsCache()
	}
	a.settingsCLIRow(c, pal)
	sep()
	var detected []string
	for _, tgt := range a.agentSkillTargets {
		if tgt.Detected {
			detected = append(detected, tgt.Agent)
		}
	}
	skillNote := i18n.T("将 SKILL.md 与富格式规范写入本机 Agent 技能目录")
	if len(detected) > 0 {
		skillNote = fmt.Sprintf(i18n.T("已检测到 %s，点击即可安装或更新"), strings.Join(detected, " / "))
	}
	binCmd := a.agentCommandPath()
	row("agent-skill", i18n.T("Agent Skill 技能包"), skillNote, func() {
		if settingsBtn(c, pal, "install-skill", i18n.T("一键安装 Skill"), sbtnPrimary, false).Clicked() {
			a.installAgentSkillsAction()
		}
		if settingsBtn(c, pal, "copy-skill", i18n.T("复制 Skill 内容"), sbtnSecondary, false).Clicked() {
			c.WriteClipboard(agentmcp.SkillMarkdown(binCmd))
			a.notify("已复制 Agent Skill 内容。")
		}
	})
	sep()
	row("agent-mcp", i18n.T("MCP Server 配置"), i18n.T("通过 arcmd mcp 接入；窗口打开时经本机 IPC 实时刷新并保留 ⌘Z 撤销"), func() {
		if settingsBtn(c, pal, "copy-mcp", i18n.T("复制 MCP 配置"), sbtnSecondary, false).Clicked() {
			c.WriteClipboard(agentmcp.MCPConfigJSON(binCmd))
			a.notify("已复制 MCP 配置 JSON。")
		}
		if settingsBtn(c, pal, "copy-format-spec", i18n.T("复制富格式规范"), sbtnSecondary, false).Clicked() {
			c.WriteClipboard(agentmcp.FormatGuide("all"))
			a.notify("已复制 ArcMD 富格式规范。")
		}
	})
}

// lastRunes are the last n characters of s, to tell keys apart.
func lastRunes(s string, n int) string {
	r := []rune(s)
	return string(r[max(0, len(r)-n):])
}

// modelsNote says how the model list stands, under the row's label.
func (a *App) modelsNote() string {
	q := &a.qa
	switch {
	case q.modelsBusy:
		return i18n.T("正在获取模型列表…")
	case q.modelsErr != nil:
		return i18n.T("没有拿到列表，可手动输入")
	case len(q.models) > 0:
		return fmt.Sprintf(i18n.T("共 %d 个可用模型"), len(q.models))
	case q.modelsFor != "":
		return i18n.T("服务没有列出模型，请手动输入")
	case a.modelListSettings().CheckService() != nil:
		return i18n.T("先填写 Base URL 和 API Key，再获取模型")
	}
	return i18n.T("点「获取模型」选择，或直接输入")
}

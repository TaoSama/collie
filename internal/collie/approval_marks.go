package collie

import (
	"regexp"
	"slices"
	"strings"
)

type approvalMark struct {
	Label string `json:"label"`
	Tone  string `json:"tone"`
}

var (
	approvalGitStatus = regexp.MustCompile(`^git status(?: --short| -s)?$`)
	approvalGitPush   = regexp.MustCompile(`^git push(?: |$)`)
	approvalDelete    = regexp.MustCompile(`^rm(?: |$)`)
	approvalDomain    = regexp.MustCompile(`(?i)^(?:[a-z0-9-]+\.)+[a-z]{2,}$`)
)

// classifyApproval describes a parsed dialog for display. Keep these labels
// out of detection, auto-answering and the signature used to submit a choice.
func classifyApproval(a Approval) *approvalMark {
	labels := choiceLabels(a)
	hint := strings.ToLower(a.Hint)
	if strings.HasPrefix(hint, "enter submit") && strings.Contains(hint, "main prompt") ||
		slices.Contains(labels, "Chat about this") && strings.HasPrefix(hint, "enter to select") {
		return &approvalMark{"用户问答 · 任务选项", "ok"}
	}

	lines := trimBlank(strings.Split(claudeApprovalCountdown.ReplaceAllString(a.Question, ""), "\n"))
	if len(lines) == 0 {
		return nil
	}
	prompt := strings.TrimSpace(lines[len(lines)-1])
	for i := len(lines) - 1; i >= 0; i-- {
		heading := strings.ToLower(strings.TrimSpace(lines[i]))
		switch {
		case heading == "folder access" && slices.ContainsFunc(labels, isTrustChoice):
			body := strings.ToLower(oneLine(strings.Join(lines[i+1:], "\n")))
			if strings.Contains(body, "trust this folder?") {
				if strings.Contains(body, "apply to the repository root:") {
					return &approvalMark{"目录信任 · Git 仓库", "attn"}
				}
				return &approvalMark{"目录信任 · 工作区", "attn"}
			}
		case heading == "accessing workspace:" && slices.ContainsFunc(labels, isTrustChoice):
			if trustDialogDir(a) != "" {
				return &approvalMark{"目录信任 · 工作区", "attn"}
			}
		case heading == "hooks need review" && slices.Contains(labels, "Review hooks"):
			return hooksApprovalMark(lines[i+1:])
		case strings.HasPrefix(heading, "update available ·") && slices.Contains(labels, "Skip until next version"):
			for _, label := range labels {
				if strings.HasPrefix(label, "Update now (runs `npm install -g ") ||
					strings.HasPrefix(label, "Update now (runs `npm install --global ") {
					return &approvalMark{"CLI 升级 · 全局安装", "attn"}
				}
			}
			return &approvalMark{"CLI 升级 · 来源不明", "attn"}
		case heading == "select login method:" && slices.Contains(labels, "Google OAuth"):
			return &approvalMark{"登录 · 选择认证方式", "ok"}
		case heading == "read file" && prompt == "Do you want to proceed?" && slices.Contains(labels, "Yes"):
			return &approvalMark{"读取文件 · 会话授权", "attn"}
		case heading == "edit file" && prompt == "Do you want to make this edit?" && slices.Contains(labels, "Yes"):
			return &approvalMark{"改文件 · 工作区", "attn"}
		case heading == "approve this project mcp server?" && slices.Contains(labels, "Always allow for this project"):
			return &approvalMark{"MCP 授权 · 项目配置", "attn"}
		case heading == "allow this tool to open a browser?" && slices.Contains(labels, "Always allow") &&
			strings.HasPrefix(prompt, "Open ") && strings.TrimSpace(strings.Join(lines[i+1:], "\n")) == prompt:
			return &approvalMark{"工具授权 · 浏览器", "attn"}
		case heading == "allow network access?" && slices.Contains(labels, "Allow once"):
			host := strings.ToLower(strings.TrimSpace(strings.Join(lines[i+1:], "\n")))
			if approvalDomain.MatchString(host) && !strings.HasSuffix(host, ".local") && !strings.HasSuffix(host, ".localhost") {
				return &approvalMark{"联网 · 外部域名", "attn"}
			}
		case heading == "would you like to run the following command outside the sandbox?" && slices.Contains(labels, "Yes, proceed"):
			return &approvalMark{"执行命令 · 沙箱外", "attn"}
		case heading == "bash command":
			// Claude's command ends at the prompt, after any wrapped lines.
			if prompt == "Do you want to proceed?" && i+1 < len(lines)-1 {
				return commandApprovalMark(strings.TrimSpace(strings.Join(lines[i+1:len(lines)-1], "\n")))
			}
			return nil
		case heading == "run command?" || heading == "would you like to run the following command?":
			command := strings.TrimSpace(strings.Join(lines[i+1:], "\n"))
			return commandApprovalMark(strings.TrimPrefix(command, "$ "))
		}
	}
	return nil
}

func hooksApprovalMark(lines []string) *approvalMark {
	var global, project bool
	for _, line := range lines {
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "source: global":
			global = true
		case "source: project":
			project = true
		}
	}
	switch {
	case global && !project:
		return &approvalMark{"Hooks · 全局", "ok"}
	case project && !global:
		return &approvalMark{"Hooks · 项目", "attn"}
	default:
		return &approvalMark{"Hooks · 来源不明", "attn"}
	}
}

func commandApprovalMark(command string) *approvalMark {
	flat := oneLine(command)
	switch {
	case approvalDelete.MatchString(flat):
		return &approvalMark{"执行命令 · 可能删除", "danger"}
	case approvalGitPush.MatchString(flat):
		return &approvalMark{"执行命令 · 推送远端", "attn"}
	case !strings.Contains(command, "\n") && approvalGitStatus.MatchString(flat):
		return &approvalMark{"执行命令 · 查看状态", "ok"}
	default:
		return nil
	}
}

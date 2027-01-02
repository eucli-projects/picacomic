package ciroute

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

const githubHost = "github.com"

var validSlugSegmentRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// ParseGitHubRepoSlug parses a GitHub remote URL (HTTPS, HTTP, SCP-style SSH, or ssh://)
// into a canonical "owner/repo" slug suitable for `gh -R <owner/repo>`.
func ParseGitHubRepoSlug(rawURL string) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", fmt.Errorf("origin 远端 URL 为空")
	}
	if strings.ContainsAny(trimmed, " \t\r\n") {
		return "", fmt.Errorf("origin 远端 URL 包含空白字符: %q", trimmed)
	}

	host, rawPath, err := splitGitHubHostAndPath(trimmed)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(host, githubHost) {
		return "", fmt.Errorf("origin 远端主机 %q 不是 %s，无法构造 gh -R owner/repo", host, githubHost)
	}
	return normalizeOwnerRepoPath(rawPath, trimmed)
}

func splitGitHubHostAndPath(trimmed string) (string, string, error) {
	if strings.Contains(trimmed, "://") {
		u, err := url.Parse(trimmed)
		if err != nil {
			return "", "", fmt.Errorf("无法解析 origin 远端 URL %q: %w", trimmed, err)
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme != "https" && scheme != "http" && scheme != "ssh" {
			return "", "", fmt.Errorf("不支持的 origin 远端协议 %q: %q", u.Scheme, trimmed)
		}
		host := u.Hostname()
		if host == "" {
			return "", "", fmt.Errorf("origin 远端 URL 缺少主机名: %q", trimmed)
		}
		return host, u.Path, nil
	}

	// SCP-style SSH syntax: git@github.com:owner/repo(.git)
	atIdx := strings.IndexByte(trimmed, '@')
	colonIdx := strings.IndexByte(trimmed, ':')
	if atIdx <= 0 || colonIdx <= atIdx+1 {
		return "", "", fmt.Errorf("无法识别的 origin 远端 URL 格式: %q", trimmed)
	}
	user := trimmed[:atIdx]
	host := trimmed[atIdx+1 : colonIdx]
	if strings.Contains(user, "/") || strings.Contains(host, "/") {
		return "", "", fmt.Errorf("非法的 SSH 远端主机格式: %q", trimmed)
	}
	return host, trimmed[colonIdx+1:], nil
}

func normalizeOwnerRepoPath(rawPath, original string) (string, error) {
	cleaned := strings.Trim(rawPath, "/")
	cleaned = strings.TrimSuffix(cleaned, ".git")
	cleaned = strings.TrimSuffix(cleaned, "/")
	parts := strings.Split(cleaned, "/")
	if len(parts) != 2 {
		return "", fmt.Errorf("origin 远端路径不是两段式 owner/repo: %q", original)
	}
	owner, repo := parts[0], parts[1]
	if !isValidSlugSegment(owner) || !isValidSlugSegment(repo) {
		return "", fmt.Errorf("origin 远端 owner/repo 包含非法段: %q", original)
	}
	return owner + "/" + repo, nil
}

func isValidSlugSegment(seg string) bool {
	if seg == "" || seg == "." || seg == ".." {
		return false
	}
	return validSlugSegmentRe.MatchString(seg)
}

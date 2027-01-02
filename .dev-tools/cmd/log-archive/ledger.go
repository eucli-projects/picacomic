package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const ledgerFileName = "ledger.json"

// LedgerDocument is the machine-readable rolling index written atomically to ledger.json.
type LedgerDocument struct {
	SchemaVersion int           `json:"schemaVersion"`
	Category      string        `json:"category"`
	Count         int           `json:"count"`
	MaxEntries    int           `json:"maxEntries"`
	UpdatedAt     string        `json:"updatedAt"`
	Entries       []LedgerEntry `json:"entries"`
}

// LedgerEntry mirrors the structured frontmatter of one retained archived log entry.
type LedgerEntry struct {
	Timestamp string         `json:"timestamp"`
	Slug      string         `json:"slug"`
	Category  string         `json:"category"`
	Status    string         `json:"status"`
	Title     string         `json:"title"`
	Filename  string         `json:"filename"`
	Meta      map[string]any `json:"meta,omitempty"`
}

func renderLedgerJSON(dir, category string, retainedAsc []string, maxEntries int, updatedAt time.Time) ([]byte, error) {
	entries := make([]LedgerEntry, 0, len(retainedAsc))
	for i := len(retainedAsc) - 1; i >= 0; i-- {
		name := retainedAsc[i]
		entries = append(entries, readLedgerEntry(filepath.Join(dir, name), name, category))
	}
	doc := LedgerDocument{
		SchemaVersion: 1,
		Category:      category,
		Count:         len(entries),
		MaxEntries:    maxEntries,
		UpdatedAt:     updatedAt.UTC().Format(time.RFC3339),
		Entries:       entries,
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("编码 %s 失败: %w", ledgerFileName, err)
	}
	return append(raw, '\n'), nil
}

func readLedgerEntry(absPath, filename, defaultCategory string) LedgerEntry {
	entry := LedgerEntry{
		Timestamp: fallbackTimestampFromName(filename),
		Slug:      fallbackSlugFromName(filename),
		Category:  defaultCategory,
		Status:    "info",
		Title:     filename,
		Filename:  filename,
	}
	raw, err := os.ReadFile(absPath)
	if err != nil {
		return entry
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	if len(lines) < 3 || strings.TrimSpace(lines[0]) != "---" {
		return entry
	}
	inMeta := false
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "---" {
			break
		}
		if inMeta {
			if strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "\t") {
				parseFrontmatterMetaLine(strings.TrimSpace(line), &entry)
				continue
			}
			inMeta = false
		}
		if strings.TrimSpace(line) == "meta:" {
			inMeta = true
			continue
		}
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		applyFrontmatterTopField(line, &entry)
	}
	return entry
}

func applyFrontmatterTopField(line string, entry *LedgerEntry) {
	k, v, ok := strings.Cut(line, ":")
	if !ok {
		return
	}
	val := unquoteFrontmatterScalar(v)
	if val == "" {
		return
	}
	switch strings.TrimSpace(k) {
	case "timestamp":
		entry.Timestamp = val
	case "slug":
		entry.Slug = val
	case "category":
		entry.Category = val
	case "status":
		entry.Status = val
	case "title":
		entry.Title = val
	}
}

func parseFrontmatterMetaLine(trimmed string, entry *LedgerEntry) {
	k, v, ok := strings.Cut(trimmed, ":")
	if !ok {
		return
	}
	key := strings.TrimSpace(k)
	if key == "" {
		return
	}
	if entry.Meta == nil {
		entry.Meta = map[string]any{}
	}
	entry.Meta[key] = parseFrontmatterMetaValue(strings.TrimSpace(v))
}

func parseFrontmatterMetaValue(raw string) any {
	if raw == "" || raw == "null" {
		return nil
	}
	if raw == "true" {
		return true
	}
	if raw == "false" {
		return false
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var parsed any
	if err := dec.Decode(&parsed); err == nil && !dec.More() {
		return parsed
	}
	return unquoteFrontmatterScalar(raw)
}

func fallbackTimestampFromName(filename string) string {
	stamp, _, ok := strings.Cut(filename, "-")
	if !ok {
		return ""
	}
	if parsed, err := time.Parse(utcStampLayout, stamp); err == nil {
		return parsed.UTC().Format(time.RFC3339)
	}
	return stamp
}

func fallbackSlugFromName(filename string) string {
	trimmed := strings.TrimSuffix(filename, ".md")
	_, afterStamp, ok := strings.Cut(trimmed, "-")
	if !ok {
		return trimmed
	}
	_, slug, ok := strings.Cut(afterStamp, "-")
	if !ok {
		return afterStamp
	}
	return slug
}

func unquoteFrontmatterScalar(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) >= 2 && trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"' {
		if unquoted, err := strconv.Unquote(trimmed); err == nil {
			return unquoted
		}
	}
	if len(trimmed) >= 2 && trimmed[0] == '\'' && trimmed[len(trimmed)-1] == '\'' {
		return trimmed[1 : len(trimmed)-1]
	}
	return trimmed
}

package testdatagen

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	picaAppID              = "picacomic"
	picaBaseDesktopID      = "com.fastwindow.picacomic"
	picaDefaultOverrideDir = "C:/sandbox/fastwindow/picacomic/override-data"
)

// RequiredFlutterFixtureTopics lists the mandatory PicaComic FastWindow state
// fixture topics that must stay registered in the finalized testdata catalog.
var RequiredFlutterFixtureTopics = []string{
	"corrupt-shared-prefs",
	"legacy-window-bounds",
	"override-launch-config",
	"multi-instance-state",
}

// HighRiskCorpus provides deterministic edge-case strings for property/fuzz/curated topics.
var HighRiskCorpus = []string{
	"",
	"   ",
	"中文与 emoji 🐉 测试",
	"line1\nline2\t\"quoted\"\\'slash\\",
	"../traversal/attempt",
	"__proto__",
	"constructor",
}

// NewReferenceRegistry constructs the finalized PicaComic FastWindow test-data registry:
// minimal portable instance-root base, curated & randomized stress batches, and real
// PicaComic FastWindow state/failure fixtures aligned with lib/fast_window/*.dart.
func NewReferenceRegistry() *Registry {
	reg := NewRegistry(seedFlutterBaseFiles)

	reg.RegisterTopic(TopicAtom{
		Name:        "minimal",
		Description: "最小可启动 PicaComic 便携基底（user-data/shared_preferences.json 与同级 window-bounds.json）",
		Run:         verifyFlutterBaseFilesPresent,
	})

	reg.RegisterTopic(TopicAtom{
		Name:        "showcase",
		Description: "高质量固化边缘语料与 PicaComic 演示偏好批次（含中文、转义、空值与原型污染键）",
		Run: func(ctx *AtomContext) error {
			if ctx.BatchIndex == 1 {
				if err := ctx.WriteJSON("user-data/shared_preferences.json", map[string]any{
					"flutter.picacomic.themeMode":   "dark",
					"flutter.picacomic.readerMode":  "continuous",
					"flutter.picacomic.showcaseTag": "eucli-testdata showcase (" + ctx.BatchPrefix + ")",
				}); err != nil {
					return err
				}
			}
			return ctx.WriteJSON(fmt.Sprintf("user-data/batches/%s/showcase.json", ctx.BatchPrefix), map[string]any{
				"batch":  ctx.BatchPrefix,
				"corpus": HighRiskCorpus,
				"custom": ctx.Custom,
			})
		},
	})

	reg.RegisterTopic(TopicAtom{
		Name:        "stress",
		Description: "受控固定种子随机规模样本（写入 user-data/batches/<batch>/stress.json，支持 --append）",
		Run: func(ctx *AtomContext) error {
			items := make([]map[string]any, 0, ctx.Scale)
			for i := 0; i < ctx.Scale; i++ {
				items = append(items, map[string]any{
					"id":     fmt.Sprintf("%s-rand-%03d", ctx.BatchPrefix, i+1),
					"weight": ctx.RNG.IntN(1000),
					"tag":    HighRiskCorpus[ctx.RNG.IntN(len(HighRiskCorpus))],
				})
			}
			return ctx.WriteJSON(fmt.Sprintf("user-data/batches/%s/stress.json", ctx.BatchPrefix), map[string]any{
				"batch": ctx.BatchPrefix,
				"count": len(items),
				"items": items,
			})
		},
	})

	reg.RegisterTopic(TopicAtom{
		Name:          "corrupt-shared-prefs",
		Description:   "冻结独立故障样本：截断损坏的 user-data/shared_preferences.json（验备份隔离与恢复）",
		StandaloneRaw: true,
		Run: func(ctx *AtomContext) error {
			return ctx.WriteFile(
				"user-data/shared_preferences.json",
				[]byte(`{"flutter.picacomic.themeMode": "dark", "flutter.picacomic.showcaseTag": "truncated`),
			)
		},
	})

	reg.RegisterTopic(TopicAtom{
		Name:        "legacy-window-bounds",
		Description: "历史异常窗口边界样本：屏外/超小尺寸 window-bounds.json（对齐 PersistedWindowBounds 五字段）",
		Run: func(ctx *AtomContext) error {
			return ctx.WriteJSON("window-bounds.json", map[string]any{
				"x":         -32000,
				"y":         -32000,
				"width":     160,
				"height":    28,
				"maximized": false,
			})
		},
	})

	reg.RegisterTopic(TopicAtom{
		Name:        "override-launch-config",
		Description: "非默认启动覆写样本：合法 launch.local.json（仅含 LaunchConfig 允许的 instance 与 dataDir 字段）",
		Run:         runOverrideLaunchConfigTopic,
	})

	reg.RegisterTopic(TopicAtom{
		Name:        "multi-instance-state",
		Description: "多实例活跃运行态样本：实例根 single-instance.json 控制端口与单实例元数据",
		Run:         runMultiInstanceStateTopic,
	})

	reg.RegisterPreset(Preset{
		Name:        "minimal",
		Description: "最小可启动 PicaComic FastWindow 便携基底",
		Topics:      []string{"minimal"},
	})
	reg.RegisterPreset(Preset{
		Name:        "showcase",
		Description: "基底 + 演示偏好与固化高危语料样例",
		Topics:      []string{"minimal", "showcase"},
	})
	reg.RegisterPreset(Preset{
		Name:        "stress",
		Description: "基底 + 受控随机批量样本",
		Topics:      []string{"minimal", "stress"},
	})
	reg.RegisterPreset(Preset{
		Name:        "corrupt-shared-prefs",
		Description: "冻结损坏偏好文件故障恢复演练样本",
		Topics:      []string{"corrupt-shared-prefs"},
	})
	reg.RegisterPreset(Preset{
		Name:        "legacy-window-bounds",
		Description: "屏外/超小窗口边界纠偏演练样本",
		Topics:      []string{"minimal", "legacy-window-bounds"},
	})
	reg.RegisterPreset(Preset{
		Name:        "override-launch-config",
		Description: "非默认 instance 与 dataDir 覆写 launch.local.json 样本",
		Topics:      []string{"minimal", "override-launch-config"},
	})
	reg.RegisterPreset(Preset{
		Name:        "multi-instance-state",
		Description: "活跃 single-instance.json 控制端口多实例状态样本",
		Topics:      []string{"minimal", "multi-instance-state"},
	})
	return reg
}

func seedFlutterBaseFiles(ctx *AtomContext) error {
	if err := ctx.WriteJSON("user-data/shared_preferences.json", map[string]any{
		"flutter.picacomic.themeMode":   "system",
		"flutter.picacomic.readerMode":  "paged",
		"flutter.picacomic.showcaseTag": "",
	}); err != nil {
		return err
	}
	return ctx.WriteJSON("window-bounds.json", map[string]any{
		"x":         160,
		"y":         120,
		"width":     1120,
		"height":    740,
		"maximized": false,
	})
}

func verifyFlutterBaseFilesPresent(ctx *AtomContext) error {
	for _, rel := range []string{"user-data/shared_preferences.json", "window-bounds.json"} {
		full := filepath.Join(ctx.OutDir, filepath.FromSlash(rel))
		raw, err := os.ReadFile(full)
		if err != nil {
			return fmt.Errorf("缺少 PicaComic 基底文件 %s: %w", rel, err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("PicaComic 基底文件 %s JSON 损坏: %w", rel, err)
		}
	}
	return nil
}

func runOverrideLaunchConfigTopic(ctx *AtomContext) error {
	instance := "sandbox-override"
	dataDir := picaDefaultOverrideDir

	for k := range ctx.Custom {
		if k != "instance" && k != "dataDir" {
			return fmt.Errorf("override-launch-config 仅支持 instance 与 dataDir 字段，收到非法键 %q", k)
		}
	}
	if rawInst, ok := ctx.Custom["instance"]; ok {
		s, isStr := rawInst.(string)
		if !isStr || strings.TrimSpace(s) == "" {
			return fmt.Errorf("override-launch-config 的 instance 必须是非空字符串")
		}
		instance = strings.TrimSpace(s)
	}
	if rawDir, ok := ctx.Custom["dataDir"]; ok {
		s, isStr := rawDir.(string)
		if !isStr || strings.TrimSpace(s) == "" {
			return fmt.Errorf("override-launch-config 的 dataDir 必须是非空字符串")
		}
		dataDir = strings.TrimSpace(s)
	}

	return ctx.WriteJSON("launch.local.json", map[string]any{
		"instance": instance,
		"dataDir":  dataDir,
	})
}

func runMultiInstanceStateTopic(ctx *AtomContext) error {
	const basePort = 41000
	controlPort := basePort + ctx.RNG.IntN(9000)
	syntheticPID := 40000 + ctx.RNG.IntN(9000)
	instanceName := "sandbox-a"

	return ctx.WriteJSON("single-instance.json", map[string]any{
		"appId":             picaAppID,
		"desktopIdentifier": picaBaseDesktopID + "." + instanceName,
		"serverId":          "single-instance",
		"addr":              fmt.Sprintf("127.0.0.1:%d", controlPort),
		"token":             ctx.DeterministicToken("single-instance"),
		"pid":               syntheticPID,
		"updatedAt":         ctx.Clock.UnixMilli(),
	})
}

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"picacomic-devtools/common/ciroute"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ci-route", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "仓库根目录路径")
	mode := fs.String("mode", "route", "执行模式：route（默认路由验收）| status（查询近期运行）| watch（盯盘运行中任务）")
	action := fs.String("action", "verify-all", "当前逻辑动作名")
	localAction := fs.String("local-action", "", "离线本地兜底动作名（默认 <action>-local）")
	workflow := fs.String("workflow", "ci.yml", "目标 GitHub Actions 工作流文件名")
	interval := fs.Int("interval", 30, "轮询间隔秒数（最小 10 秒）")
	limit := fs.Int("limit", 5, "status 模式显示的最近运行条数")
	rerun := fs.Bool("rerun", false, "忽略同提交历史结果并强制触发新运行")
	fs.Usage = func() {
		_, _ = fmt.Fprintf(stdout, "用法: ci-route [选项]\n\n基于 origin 远端仓库显式传递 -R <owner/repo>，将重型验证路由至云端 GitHub Actions CI 或查询/盯盘云端运行。\n")
		fs.SetOutput(stdout)
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return ciroute.ExitBlocked
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "[ci-route] 不支持额外位置参数: %s\n", strings.Join(fs.Args(), " "))
		return ciroute.ExitBlocked
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	router := ciroute.NewRouter(*root, stdout, stderr)

	switch strings.ToLower(strings.TrimSpace(*mode)) {
	case "route":
		return router.Run(ctx, ciroute.Options{
			Action:      *action,
			LocalAction: *localAction,
			Workflow:    *workflow,
			IntervalSec: *interval,
			ForceRerun:  *rerun,
		})
	case "status":
		return router.RunStatus(ctx, *limit)
	case "watch":
		return router.RunWatch(ctx, *interval)
	default:
		_, _ = fmt.Fprintf(stderr, "[ci-route] 不支持的 --mode 值 %q（仅支持 route|status|watch）\n", *mode)
		return ciroute.ExitBlocked
	}
}

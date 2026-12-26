package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/NeverTeaser/apex/internal/bridge/app"
	"github.com/NeverTeaser/apex/internal/bridge/collab"
	bridgecfg "github.com/NeverTeaser/apex/internal/bridge/config"
	"github.com/NeverTeaser/apex/internal/bridge/proxy"
)

func main() {
	if os.Getenv("AX_SANDBOX_SHELL") == "1" {
		fmt.Fprintln(os.Stderr, "[agent-bridge] nested execution inside sandbox shell is restricted")
		os.Exit(1)
	}
	if len(os.Args) >= 2 {
		switch os.Args[1] {
		case "mcp-server":
			cfg, err := bridgecfg.LoadFromEnv()
			if err != nil {
				fmt.Fprintf(os.Stderr, "[ax-hub-mcp] config error: %v\n", err)
				os.Exit(1)
			}
			if err := collab.RunMCPServer(os.Stdin, os.Stdout, collab.NewClient(cfg)); err != nil {
				fmt.Fprintf(os.Stderr, "[ax-hub-mcp] error: %v\n", err)
				os.Exit(1)
			}
			return
		case "collab":
			cfg, err := bridgecfg.LoadFromEnv()
			if err != nil {
				fmt.Fprintf(os.Stderr, "[ax-hub-collab] config error: %v\n", err)
				os.Exit(1)
			}
			os.Exit(collab.RunCLI(os.Args[2:], cfg))
		case "swarm":
			cfg, err := bridgecfg.LoadFromEnv()
			if err != nil {
				fmt.Fprintf(os.Stderr, "[ax-hub-swarm] config error: %v\n", err)
				os.Exit(1)
			}
			os.Exit(collab.RunSwarmCLI(os.Args[2:], cfg))
		case "mcp-filter":
			os.Exit(proxy.RunMCPFilterStdioSubcommand(os.Args[2:]))
		default:
			fmt.Fprintf(os.Stderr, "[agent-bridge] unsupported argument %q\n", os.Args[1])
			os.Exit(2)
		}
	}

	cfg, err := bridgecfg.LoadFromEnv()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[agent-bridge] load config failed: %v\n", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := app.Run(ctx, cfg); err != nil {
		fmt.Fprintf(os.Stderr, "[agent-bridge] fatal: %v\n", err)
		os.Exit(1)
	}
}

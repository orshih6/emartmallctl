package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/orshih6/emartmallctl/internal/mcpserver"
)

// mcpTokenEnv holds the bearer token the --http mode requires.
const mcpTokenEnv = "EMARTMALLCTL_MCP_TOKEN"

func mcpCmd() *cobra.Command {
	var opts mcpserver.Options
	var addr string
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Serve emartmallctl as an MCP server (stdio, or streamable HTTP with --http)",
		Long: "Runs a Model Context Protocol server for Claude Code or another MCP client, signed in\n" +
			"with the saved login (`emartmallctl login`; signed out, only the public tools work).\n" +
			"No tool checks out, orders or pays. The cart and wishlist tools change nothing\n" +
			"without confirm=true; --read-only leaves them out entirely.\n\n" +
			"--http ADDR serves streamable HTTP at /mcp instead of stdio. Every request needs\n" +
			"\"Authorization: Bearer $" + mcpTokenEnv + "\" (at least 16 characters); GET /healthz\n" +
			"answers \"ok\" without it.\n\nTools: " +
			strings.Join(mcpserver.New(nil, nil, "", mcpserver.Options{}).ToolNames(), ", "),
		Example: "  claude mcp add emartmall -- emartmallctl mcp\n" +
			"  claude mcp add emartmall -- emartmallctl mcp --read-only\n" +
			"  EMARTMALLCTL_MCP_TOKEN=... emartmallctl mcp --http :8811",
		Args: cobra.NoArgs,
		RunE: run(func(a *app, _ []string) error {
			if a.sess == nil {
				fmt.Fprintln(a.errOut, "emartmallctl mcp: not signed in; only public tools will work")
			}
			srv := mcpserver.New(a.client, a.sess, buildVersion(), opts)
			if addr == "" {
				return srv.RunStdio(a.ctx)
			}
			token := os.Getenv(mcpTokenEnv)
			if len(token) < mcpserver.MinTokenLen {
				return fmt.Errorf("--http needs %s set to a token of at least %d characters", mcpTokenEnv, mcpserver.MinTokenLen)
			}
			fmt.Fprintf(a.errOut, "emartmallctl mcp: serving streamable HTTP on %s/mcp\n", addr)
			return srv.ServeHTTP(a.ctx, addr, token)
		}),
	}
	cmd.Flags().BoolVar(&opts.ReadOnly, "read-only", false, "offer no tool that changes the cart or the wishlist")
	cmd.Flags().StringVar(&addr, "http", "", "serve streamable HTTP on this address (e.g. :8811) instead of stdio")
	return cmd
}

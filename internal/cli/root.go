// Package cli implements emartmallctl's commands.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/orshih6/emartmallctl/internal/api"
	"github.com/orshih6/emartmallctl/internal/session"
)

// Exit statuses scripts can rely on.
const (
	exitAuth      = 3   // not signed in, or the session expired
	exitAPI       = 4   // the API refused the request
	exitNetwork   = 5   // the site could not be reached
	exitBlocked   = 6   // the path is one this tool never calls
	exitInterrupt = 130 // SIGINT
)

var version string

func buildVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		// `go install …@v0.1.0` stamps the module version.
		if v := info.Main.Version; v != "" && v != "(devel)" {
			return v
		}
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" && len(s.Value) >= 12 {
				return s.Value[:12]
			}
		}
	}
	return "dev"
}

var (
	flagJSON  bool
	flagStore string
)

type app struct {
	ctx    context.Context
	client *api.Client
	sess   *session.Session
	out    io.Writer
	errOut io.Writer
}

// newApp builds the client. The base URL comes only from the real environment,
// never from a file, so nothing on disk can redirect the token elsewhere.
//
// A session file that cannot be read is treated as signed out (with a
// warning), so a damaged file never blocks the commands that need no account.
func newApp(ctx context.Context, out, errOut io.Writer) (*app, error) {
	c := api.New(os.Getenv("EMARTMALL_API_URL"))
	s, err := session.Load()
	if err != nil {
		fmt.Fprintf(errOut, "warning: ignoring the saved session (%v); run `emartmallctl login` again\n", err)
		s = nil
	}
	a := &app{ctx: ctx, client: c, sess: s, out: out, errOut: errOut}
	if s != nil {
		c.Token = s.Token
	}
	switch {
	case flagStore == "all":
		c.Store = ""
	case flagStore != "":
		c.Store = flagStore
	case s != nil:
		if !s.StoreChecked {
			a.rememberStore() // sessions saved before the store was kept
		}
		c.Store = s.Store
	}
	return a, nil
}

// rememberStore looks up the main address's store code and saves it in the
// session. A failure only means searches show every store, so it warns.
func (a *app) rememberStore() {
	code, err := mainStore(a)
	if err != nil {
		if !errors.Is(err, api.ErrAuth) {
			fmt.Fprintf(a.errOut, "warning: could not look up your store: %v\n", err)
		}
		return
	}
	a.sess.Store, a.sess.StoreChecked = code, true
	if err := session.Save(a.sess); err != nil {
		fmt.Fprintf(a.errOut, "warning: could not save the session: %v\n", err)
	}
}

// mainStore is the store code (sectorcd) of the main delivery address, as the
// site picks it. Empty when the account has no address.
func mainStore(a *app) (string, error) {
	var c struct {
		Addrs []rec `json:"addrs"`
		Main  rec   `json:"main"`
	}
	if _, err := a.client.Get(a.ctx, "/customer", &c); err != nil {
		return "", err
	}
	if code := c.Main.str("sectorcd"); code != "" {
		return code, nil
	}
	for _, ad := range c.Addrs {
		if ad.num("ismain") == 1 && ad.str("sectorcd") != "" {
			return ad.str("sectorcd"), nil
		}
	}
	for _, ad := range c.Addrs {
		if code := ad.str("sectorcd"); code != "" {
			return code, nil
		}
	}
	return "", nil
}

// needLogin fails early, without a request, when there is no session.
func (a *app) needLogin() error {
	if a.sess == nil {
		return api.ErrAuth
	}
	return nil
}

// printJSON writes raw API data indented.
func (a *app) printJSON(raw json.RawMessage) error {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		_, err = a.out.Write(append(raw, '\n'))
		return err
	}
	enc := json.NewEncoder(a.out)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// NewRoot returns the root command.
func NewRoot() *cobra.Command {
	root := &cobra.Command{
		Use:   "emartmallctl",
		Short: "Search and read emartmall.mn, and manage your cart, wishlist and orders",
		Long: `emartmallctl talks to the API behind www.emartmall.mn.

Searching, products, categories and discounts need no sign-in. The cart,
wishlist, orders and addresses need ` + "`emartmallctl login`" + ` once.

It never places an order or pays: checkout, payment and card paths are
blocked in the client itself.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       buildVersion(),
	}
	root.PersistentFlags().BoolVar(&flagJSON, "json", false, "print the API's data as JSON")
	root.PersistentFlags().StringVar(&flagStore, "store", "", `store code sent as x-store-x; signed in, your main address's store is the default; "all" sends none (see the stores command)`)

	root.AddCommand(
		searchCmd(), suggestCmd(), productCmd(), categoriesCmd(),
		listingCmd("discounts", "Products on sale now", "/product/discountproduct", "date_desc"),
		listingCmd("new", "New products", "/product/newproduct", "date_desc"),
		storesCmd(),
		loginCmd(), logoutCmd(), whoamiCmd(),
		cartCmd(), wishlistCmd(), ordersCmd(), addressesCmd(), viewedCmd(),
		apiCmd(), mcpCmd(),
	)
	return root
}

// Execute runs the CLI and returns the process exit status.
func Execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := NewRoot().ExecuteContext(ctx)
	if err == nil {
		return 0
	}
	fmt.Fprintln(os.Stderr, "error:", err)
	var apiErr *api.Error
	var blocked *api.ForbiddenError
	var netErr *api.NetError
	switch {
	case ctx.Err() != nil:
		return exitInterrupt
	case errors.Is(err, api.ErrAuth):
		return exitAuth
	case errors.As(err, &blocked):
		return exitBlocked
	case errors.As(err, &apiErr):
		return exitAPI
	case errors.As(err, &netErr):
		return exitNetwork
	}
	return 1
}

// run wraps a command body with an app.
func run(fn func(a *app, args []string) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		a, err := newApp(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr())
		if err != nil {
			return err
		}
		return fn(a, args)
	}
}

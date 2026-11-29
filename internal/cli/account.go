package cli

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/orshih6/emartmallctl/internal/api"
	"github.com/orshih6/emartmallctl/internal/session"
)

func loginCmd() *cobra.Command {
	var email string
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Sign in with your Emart email and password (only the token is saved)",
		Long: `Signs in the way the website's email form does and saves the session token.
The password is read from the terminal (or EMARTMALL_PASSWORD) and is never
written anywhere. Accounts that only sign in with Google or Facebook need a
password set on the site first.`,
		RunE: run(func(a *app, args []string) error {
			if email == "" {
				email = os.Getenv("EMARTMALL_EMAIL")
			}
			if email == "" {
				fmt.Fprint(os.Stderr, "Email: ")
				line, err := bufio.NewReader(os.Stdin).ReadString('\n')
				if err != nil && line == "" {
					return err
				}
				email = strings.TrimSpace(line)
			}
			password := os.Getenv("EMARTMALL_PASSWORD")
			if password == "" {
				if !term.IsTerminal(int(os.Stdin.Fd())) {
					return errors.New("no terminal to read the password from: set EMARTMALL_PASSWORD")
				}
				fmt.Fprint(os.Stderr, "Password: ")
				b, err := term.ReadPassword(int(os.Stdin.Fd()))
				fmt.Fprintln(os.Stderr)
				if err != nil {
					return err
				}
				password = string(b)
			}
			if email == "" || password == "" {
				return errors.New("email and password are both needed")
			}
			a.client.Token = ""
			// The site also sends the signed-out cart to merge; we have none.
			body := map[string]any{
				"email": email, "password": password,
				"addProductList": []any{}, "addMerchantProductList": []any{},
			}
			var res struct {
				Info struct {
					AccessToken  string `json:"access_token"`
					CustomerInfo rec    `json:"customerInfo"`
				} `json:"info"`
			}
			if _, err := a.client.Do(a.ctx, "POST", "/login/userlogin", body, &res); err != nil {
				var apiErr *api.Error
				if errors.As(err, &apiErr) && apiErr.Message == "" {
					return errors.New("sign-in refused: check the email and password")
				}
				return err
			}
			if res.Info.AccessToken == "" {
				return errors.New("signed in, but the answer had no token: the API may have changed")
			}
			ci := res.Info.CustomerInfo
			s := &session.Session{
				Token:      res.Info.AccessToken,
				CustomerID: int64(ci.num("id")),
				Name:       fullName(ci),
				Email:      firstNonEmpty(ci.str("email"), email),
				SavedAt:    time.Now().UTC(),
			}
			a.client.Token, a.sess = s.Token, s
			if code, err := mainStore(a); err == nil {
				s.Store, s.StoreChecked = code, true
			} else {
				fmt.Fprintf(a.errOut, "warning: could not look up your store: %v\n", err)
			}
			if err := session.Save(s); err != nil {
				return fmt.Errorf("signed in but could not save the session: %w", err)
			}
			fmt.Fprintf(a.out, "Signed in as %s\n", firstNonEmpty(s.Name, s.Email))
			return nil
		}),
	}
	cmd.Flags().StringVar(&email, "email", "", "account email (or EMARTMALL_EMAIL)")
	return cmd
}

func logoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Sign out and forget the saved token",
		RunE: run(func(a *app, args []string) error {
			if a.sess != nil {
				// Best effort: the local token is removed either way.
				_, _ = a.client.Do(a.ctx, "POST", "/login/logout", nil, nil)
			}
			if err := session.Clear(); err != nil {
				return err
			}
			fmt.Fprintln(a.out, "Signed out")
			return nil
		}),
	}
}

func whoamiCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Who is signed in, checked against the API",
		RunE: run(func(a *app, args []string) error {
			if err := a.needLogin(); err != nil {
				return err
			}
			var c rec
			raw, err := a.client.Get(a.ctx, "/customer", &c)
			if err != nil {
				return err
			}
			if flagJSON {
				return a.printJSON(raw)
			}
			// /customer may wrap the record; look one level down too.
			if inner, ok := c["info"].(map[string]any); ok {
				c = inner
			}
			tw := newTable(a.out)
			name := fullName(c)
			fmt.Fprintf(tw, "Name\t%s\n", firstNonEmpty(name, a.sess.Name))
			fmt.Fprintf(tw, "Email\t%s\n", firstNonEmpty(c.str("email"), a.sess.Email))
			if p := c.str("phone1", "phone", "mobile"); p != "" {
				fmt.Fprintf(tw, "Phone\t%s\n", p)
			}
			fmt.Fprintf(tw, "Customer id\t%d\n", a.sess.CustomerID)
			fmt.Fprintf(tw, "Signed in\t%s\n", a.sess.SavedAt.Local().Format("2006-01-02 15:04"))
			return tw.Flush()
		}),
	}
}

// --- cart -----------------------------------------------------------------

func cartCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "cart",
		Short: "Show the cart (add, set, remove, clear change it; nothing here checks out)",
		RunE:  run(func(a *app, args []string) error { return showCart(a) }),
	}
	var qty int
	add := &cobra.Command{
		Use:   "add <sku>",
		Short: "Add a product to the cart (adds to what is already there)",
		Args:  cobra.ExactArgs(1),
		RunE: run(func(a *app, args []string) error {
			if qty < 1 {
				return errors.New("--qty must be at least 1")
			}
			return cartWrite(a, "POST", fmt.Sprintf("/basket/add/%s/%d/0?skuseq=null", api.Seg(args[0]), qty))
		}),
	}
	add.Flags().IntVar(&qty, "qty", 1, "how many to add")
	set := &cobra.Command{
		Use:   "set <sku> <qty>",
		Short: "Set how many of a product are in the cart",
		Args:  cobra.ExactArgs(2),
		RunE: run(func(a *app, args []string) error {
			n, err := strconv.Atoi(args[1])
			if err != nil || n < 1 {
				return errors.New("quantity must be a whole number of at least 1 (use `cart remove` for 0)")
			}
			return cartWrite(a, "POST", fmt.Sprintf("/basket/add/%s/%d/1?skuseq=null", api.Seg(args[0]), n))
		}),
	}
	remove := &cobra.Command{
		Use:   "remove <sku>",
		Short: "Take a product out of the cart",
		Args:  cobra.ExactArgs(1),
		RunE: run(func(a *app, args []string) error {
			return cartWrite(a, "DELETE", "/basket/delete/"+api.Seg(args[0])+"/?skuseq=null")
		}),
	}
	var yes bool
	clear := &cobra.Command{
		Use:   "clear",
		Short: "Empty the cart (needs --yes)",
		RunE: run(func(a *app, args []string) error {
			if !yes {
				return errors.New("this empties the whole cart: run again with --yes")
			}
			return cartWrite(a, "DELETE", "/basket/clear")
		}),
	}
	clear.Flags().BoolVar(&yes, "yes", false, "really empty it")
	cmd.AddCommand(add, set, remove, clear)
	return cmd
}

// cartWrite sends one cart change and shows the cart after it. It is not
// retried: an answer that never came may still have changed the cart.
func cartWrite(a *app, method, path string) error {
	if err := a.needLogin(); err != nil {
		return err
	}
	raw, err := a.client.Do(a.ctx, method, path, nil, nil)
	if err != nil {
		return err
	}
	if flagJSON {
		return a.printJSON(raw)
	}
	return showCart(a)
}

func showCart(a *app) error {
	if err := a.needLogin(); err != nil {
		return err
	}
	raw, err := a.client.Get(a.ctx, "/basket/list", nil)
	if err != nil {
		return err
	}
	if flagJSON {
		return a.printJSON(raw)
	}
	rows := records(raw, "products", "basket", "items")
	if len(rows) == 0 {
		fmt.Fprintln(a.out, "The cart is empty")
		return nil
	}
	tw := newTable(a.out)
	fmt.Fprintln(tw, "SKU\tQTY\tPRICE\tSUBTOTAL\tPRODUCT")
	var total, saved float64
	for _, r := range rows {
		q := r.num("qty", "quantity")
		// Cart rows carry the sale price as saleprice and the saving as
		// discountamount; price is the price before the sale.
		price := r.num("price")
		unit := r.num("saleprice")
		if unit <= 0 || unit > price {
			unit = price
		}
		sub := r.num("amount")
		if sub == 0 {
			sub = unit * q
		}
		total += sub
		saved += r.num("discountamount")
		title := truncate(r.str("title", "name"), 50)
		if portion := portionText(r); portion != "" {
			title += " (" + portion + ")"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", r.str("skucd"), strconv.FormatFloat(q, 'f', -1, 64),
			priceText(price, unit, 0, r.num("salepercent")), tugrik(sub), title)
	}
	fmt.Fprintf(tw, "\t\t\t%s\ttotal before delivery\n", tugrik(total))
	if saved > 0 {
		fmt.Fprintf(tw, "\t\t\t%s\tsaved by sales\n", tugrik(saved))
	}
	return tw.Flush()
}

// --- wishlist, orders, addresses, viewed ------------------------------------

func wishlistCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "wishlist",
		Short: "Show saved products (add and remove change it)",
		RunE: run(func(a *app, args []string) error {
			return listProducts(a, "/customer/wishlist", "The wishlist is empty")
		}),
	}
	add := &cobra.Command{
		Use: "add <sku>", Short: "Save a product to the wishlist", Args: cobra.ExactArgs(1),
		RunE: run(func(a *app, args []string) error {
			return writeThen(a, "POST", "/customer/wishlist/"+api.Seg(args[0])+"/0", "/customer/wishlist")
		}),
	}
	remove := &cobra.Command{
		Use: "remove <sku>", Short: "Take a product off the wishlist", Args: cobra.ExactArgs(1),
		RunE: run(func(a *app, args []string) error {
			return writeThen(a, "DELETE", "/customer/wishlist/"+api.Seg(args[0]), "/customer/wishlist")
		}),
	}
	cmd.AddCommand(add, remove)
	return cmd
}

func viewedCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "viewed",
		Short: "Products you looked at recently",
		RunE: run(func(a *app, args []string) error {
			return listProducts(a, "/customer/viewlist", "Nothing viewed yet")
		}),
	}
}

func writeThen(a *app, method, path, listPath string) error {
	if err := a.needLogin(); err != nil {
		return err
	}
	raw, err := a.client.Do(a.ctx, method, path, nil, nil)
	if err != nil {
		return err
	}
	if flagJSON {
		return a.printJSON(raw)
	}
	return listProducts(a, listPath, "The wishlist is empty")
}

func listProducts(a *app, path, empty string) error {
	if err := a.needLogin(); err != nil {
		return err
	}
	raw, err := a.client.Get(a.ctx, path, nil)
	if err != nil {
		return err
	}
	if flagJSON {
		return a.printJSON(raw)
	}
	rows := records(raw, "products", "product")
	if len(rows) == 0 {
		fmt.Fprintln(a.out, empty)
		return nil
	}
	tw := newTable(a.out)
	fmt.Fprintln(tw, "SKU\tPRICE\tPRODUCT")
	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", r.str("skucd"),
			priceText(r.num("price"), r.num("currentprice"), r.num("discountprice"), r.num("salepercent")),
			truncate(r.str("title", "name"), 60))
	}
	return tw.Flush()
}

func ordersCmd() *cobra.Command {
	var pending bool
	cmd := &cobra.Command{
		Use:   "orders",
		Short: "Your orders (`orders show <id>` for one)",
		RunE: run(func(a *app, args []string) error {
			if err := a.needLogin(); err != nil {
				return err
			}
			path := "/order/all"
			if pending {
				path = "/order/pending"
			}
			raw, err := a.client.Get(a.ctx, path, nil)
			if err != nil {
				return err
			}
			if flagJSON {
				return a.printJSON(raw)
			}
			rows := records(raw, "orders", "order")
			if len(rows) == 0 {
				fmt.Fprintln(a.out, "No orders")
				return nil
			}
			tw := newTable(a.out)
			fmt.Fprintln(tw, "ORDER\tDATE\tSTATUS\tTOTAL\tITEMS")
			for _, r := range rows {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
					r.str("id", "ordid", "ordernumber"),
					shortDate(r.str("orderdate", "insymd", "createdate", "date")),
					r.str("statusnm", "status", "orderstatus"),
					tugrik(r.num("totalamount", "amount", "total")),
					r.str("orderquantity", "itemcnt", "qty"))
			}
			return tw.Flush()
		}),
	}
	cmd.Flags().BoolVar(&pending, "pending", false, "only orders not yet paid or delivered")
	show := &cobra.Command{
		Use: "show <order-id>", Short: "One order with its products", Args: cobra.ExactArgs(1),
		RunE: run(func(a *app, args []string) error {
			if err := a.needLogin(); err != nil {
				return err
			}
			var d struct {
				Info  rec   `json:"info"`
				Items []rec `json:"items"`
			}
			raw, err := a.client.Get(a.ctx, "/order/detail/"+api.Seg(args[0]), &d)
			if err != nil {
				return err
			}
			if flagJSON {
				return a.printJSON(raw)
			}
			i := d.Info
			if i == nil {
				return fmt.Errorf("no order %s", args[0])
			}
			tw := newTable(a.out)
			row := func(k, v string) {
				if strings.TrimSpace(v) != "" {
					fmt.Fprintf(tw, "%s\t%s\n", k, v)
				}
			}
			row("Order", i.str("id")+"  (no. "+i.str("ordernumber")+")")
			row("Placed", shortDate(i.str("orddate")))
			row("Status", firstNonEmpty(i.str("customerstatusname"), i.str("status")))
			row("Delivery", strings.TrimSpace(i.str("deliveryname")+"  "+i.str("deliverydate")))
			row("Address", i.str("address"))
			row("Store", i.str("storename"))
			row("Items", tugrik(i.num("itemamount", "orderamount")))
			if v := i.num("totaldiscount"); v > 0 {
				row("Discount", tugrik(v))
			}
			row("Delivery fee", tugrik(i.num("deliveryamount", "deliveryprice")))
			row("Total", tugrik(i.num("totalamount")))
			if p := i.num("paidamt"); p > 0 {
				row("Paid", tugrik(p))
			}
			if err := tw.Flush(); err != nil {
				return err
			}
			fmt.Fprintln(a.out)
			tw = newTable(a.out)
			fmt.Fprintln(tw, "SKU\tQTY\tPRICE\tAMOUNT\tPRODUCT")
			for _, it := range d.Items {
				title := strings.TrimSpace(it.str("title"))
				if it.num("isdelete") == 1 {
					title += " [removed]"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", it.str("skucd"), it.str("qty", "orderquantity"),
					tugrik(it.num("price")), tugrik(it.num("orderamount")), truncate(title, 50))
			}
			return tw.Flush()
		}),
	}
	cmd.AddCommand(show)
	return cmd
}

func shortDate(s string) string {
	if len(s) >= 16 && s[10] == 'T' {
		return s[:10] + " " + s[11:16]
	}
	return s
}

func addressesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "addresses",
		Short: "Your saved delivery addresses",
		RunE: run(func(a *app, args []string) error {
			if err := a.needLogin(); err != nil {
				return err
			}
			raw, err := a.client.Get(a.ctx, "/customer/address", nil)
			if err != nil {
				return err
			}
			if flagJSON {
				return a.printJSON(raw)
			}
			rows := records(raw, "addrs", "address", "addresses")
			if len(rows) == 0 {
				fmt.Fprintln(a.out, "No saved addresses")
				return nil
			}
			tw := newTable(a.out)
			for _, r := range rows {
				parts := []string{r.str("citynm", "provincenm"), r.str("districtnm"), r.str("committeenm"), r.str("address")}
				fmt.Fprintf(tw, "%s\t%s\t%s\n", r.str("id"), r.str("name", "phone1"), strings.Join(nonEmpty(parts), ", "))
			}
			return tw.Flush()
		}),
	}
}

func nonEmpty(ss []string) []string {
	var out []string
	for _, s := range ss {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

// fullName joins first and last name. This site often stores the whole name
// in both fields, so a last name already inside the first one is not repeated.
func fullName(r rec) string {
	first, last := strings.TrimSpace(r.str("firstname")), strings.TrimSpace(r.str("lastname"))
	if last == "" || strings.Contains(first, last) {
		return first
	}
	if first == "" || strings.Contains(last, first) {
		return last
	}
	return first + " " + last
}

package cli

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/orshih6/emartmallctl/internal/api"
)

// searchBody is what the site's search page posts to /search/elastic.
// "value" is the words; an empty value with a catId browses a category.
type searchBody struct {
	CatID       int64  `json:"catId"`
	Store       any    `json:"store"`
	CustID      int64  `json:"custId"`
	Value       string `json:"value"`
	Attribute   string `json:"attribute"`
	Color       string `json:"color"`
	Brand       string `json:"brand"`
	Promotion   string `json:"promotion"`
	MinPrice    int64  `json:"minPrice"`
	MaxPrice    int64  `json:"maxPrice"`
	StartsWith  int    `json:"startsWith"`
	RowCount    int    `json:"rowCount"`
	OrderColumn string `json:"orderColumn"`
	Highlight   bool   `json:"highlight"`
	Fashion     int    `json:"fashion"`
}

// hit is the part of a search result the table shows.
type hit struct {
	SKU          string  `json:"skucd"`
	Title        string  `json:"title"`
	Feature      string  `json:"feature"`
	Back         string  `json:"back"`
	Price        float64 `json:"price"`
	CurrentPrice float64 `json:"currentprice"`
	Discount     float64 `json:"discountprice"`
	SalePercent  float64 `json:"salepercent"`
	Available    bool    `json:"isavailable"`
}

type searchResult struct {
	Hits struct {
		Total struct {
			Value    int    `json:"value"`
			Relation string `json:"relation"`
		} `json:"total"`
		Hits []struct {
			Source hit `json:"_source"`
			Raw    rec `json:"-"`
		} `json:"hits"`
	} `json:"hits"`
	Aggregations struct {
		Brands struct {
			Buckets struct {
				Buckets []bucket `json:"buckets"`
			} `json:"buckets"`
		} `json:"brands"`
		// Categories holds its buckets one level higher than brands, and each
		// top category nests its children.
		Categories struct {
			Buckets []bucket `json:"buckets"`
		} `json:"categories"`
		MinPrice struct {
			Value float64 `json:"value"`
		} `json:"min_price"`
		MaxPrice struct {
			Value float64 `json:"value"`
		} `json:"max_price"`
	} `json:"aggregations"`
}

// bucket keys look like "5254&&Савушкин&&Савушкин&&Resource/...": id, name, name_en, image.
type bucket struct {
	Key   string `json:"key"`
	Count int    `json:"doc_count"`
	Sub   struct {
		Buckets []bucket `json:"buckets"`
	} `json:"buckets"`
}

func (b bucket) idName() (string, string) {
	parts := strings.Split(b.Key, "&&")
	if len(parts) >= 2 {
		return parts[0], parts[1]
	}
	return b.Key, b.Key
}

var sortColumns = map[string]string{
	"relevance":  "",
	"price":      "currentprice_asc",
	"price-desc": "currentprice_desc",
	"updated":    "updateddate_desc", // last changed first; "date_desc" is ignored here
	"rating":     "rate_desc",
}

func sortNames() string {
	names := make([]string, 0, len(sortColumns))
	for k := range sortColumns {
		names = append(names, k)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

func searchCmd() *cobra.Command {
	var (
		cat         int64
		sortBy      string
		brand       string
		minP, maxP  int64
		limit, page int
		facets      bool
	)
	cmd := &cobra.Command{
		Use:   "search [words...]",
		Short: "Search products (words, or --cat to browse a category)",
		Example: `  emartmallctl search сүү
  emartmallctl search сүү --sort price --limit 10
  emartmallctl search --cat 550 --sort price
  emartmallctl search шоколад --facets`,
		RunE: run(func(a *app, args []string) error {
			words := strings.Join(args, " ")
			if words == "" && cat == 0 {
				return fmt.Errorf("give search words, or --cat ID (see `emartmallctl categories`)")
			}
			col, ok := sortColumns[sortBy]
			if !ok {
				return fmt.Errorf("unknown --sort %q (use one of: %s)", sortBy, sortNames())
			}
			if limit < 1 || limit > 100 {
				return fmt.Errorf("--limit must be 1-100")
			}
			if page < 1 {
				return fmt.Errorf("--page starts at 1")
			}
			body := searchBody{
				CatID: cat, Value: words, Brand: brand,
				MinPrice: minP, MaxPrice: maxP,
				StartsWith: (page - 1) * limit, RowCount: limit, OrderColumn: col,
			}
			if a.client.Store != "" {
				body.Store = a.client.Store
			}
			if a.sess != nil {
				body.CustID = a.sess.CustomerID
			}
			var res searchResult
			raw, err := a.client.Do(a.ctx, "POST", "/search/elastic", body, nil)
			if err != nil {
				return err
			}
			if flagJSON {
				return a.printJSON(raw)
			}
			if err := json.Unmarshal(raw, &res); err != nil {
				return fmt.Errorf("reading the search answer: %w", err)
			}
			var loose struct {
				Hits struct {
					Hits []struct {
						Source rec `json:"_source"`
					} `json:"hits"`
				} `json:"hits"`
			}
			_ = json.Unmarshal(raw, &loose)
			for i := range res.Hits.Hits {
				if i < len(loose.Hits.Hits) {
					res.Hits.Hits[i].Raw = loose.Hits.Hits[i].Source
				}
			}
			total := strconv.Itoa(res.Hits.Total.Value)
			if res.Hits.Total.Relation == "gte" {
				total += "+"
			}
			fmt.Fprintf(a.out, "%s products", total)
			if res.Aggregations.MaxPrice.Value > 0 {
				fmt.Fprintf(a.out, ", %s – %s", tugrik(res.Aggregations.MinPrice.Value), tugrik(res.Aggregations.MaxPrice.Value))
			}
			fmt.Fprintf(a.out, " (page %d)\n\n", page)
			tw := newTable(a.out)
			fmt.Fprintln(tw, "SKU\tPRICE\tPRODUCT\tDETAIL")
			for _, h := range res.Hits.Hits {
				s := h.Source
				title := s.Title
				if !s.Available {
					title += " [out of stock]"
				}
				detail := truncate(firstNonEmpty(s.Back, s.Feature), 40)
				if portion := portionText(h.Raw); portion != "" {
					detail = portion
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", s.SKU, priceText(s.Price, s.CurrentPrice, s.Discount, s.SalePercent),
					truncate(title, 50), detail)
			}
			if err := tw.Flush(); err != nil {
				return err
			}
			if facets {
				printBuckets(a, "Brands (--brand ID)", res.Aggregations.Brands.Buckets.Buckets)
				printBuckets(a, "Categories (--cat ID)", res.Aggregations.Categories.Buckets)
			}
			return nil
		}),
	}
	f := cmd.Flags()
	f.Int64Var(&cat, "cat", 0, "category id")
	f.StringVar(&sortBy, "sort", "relevance", "order: "+sortNames())
	f.StringVar(&brand, "brand", "", "brand ids, comma-separated (see --facets)")
	f.Int64Var(&minP, "min", 0, "lowest price in ₮")
	f.Int64Var(&maxP, "max", 0, "highest price in ₮")
	f.IntVar(&limit, "limit", 20, "results per page (1-100)")
	f.IntVar(&page, "page", 1, "page number")
	f.BoolVar(&facets, "facets", false, "also list the brands and categories in the results")
	return cmd
}

func printBuckets(a *app, title string, bs []bucket) {
	if len(bs) == 0 {
		return
	}
	fmt.Fprintf(a.out, "\n%s:\n", title)
	tw := newTable(a.out)
	for _, b := range bs {
		id, name := b.idName()
		fmt.Fprintf(tw, "  %s\t%s\t%d\n", id, name, b.Count)
		for _, c := range b.Sub.Buckets {
			id, name := c.idName()
			fmt.Fprintf(tw, "    %s\t%s\t%d\n", id, name, c.Count)
		}
	}
	tw.Flush()
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func suggestCmd() *cobra.Command {
	var n int
	cmd := &cobra.Command{
		Use:   "suggest <word>",
		Short: "Search words the site suggests, with product counts",
		Args:  cobra.MinimumNArgs(1),
		RunE: run(func(a *app, args []string) error {
			var rows []struct {
				Keyword string  `json:"keyword"`
				Count   float64 `json:"skucnt"`
			}
			raw, err := a.client.Get(a.ctx, "/search/searchkeyword/"+api.Seg(strings.Join(args, " "))+"/"+strconv.Itoa(n), &rows)
			if err != nil {
				return err
			}
			if flagJSON {
				return a.printJSON(raw)
			}
			tw := newTable(a.out)
			for _, r := range rows {
				fmt.Fprintf(tw, "%s\t%.0f\n", r.Keyword, r.Count)
			}
			return tw.Flush()
		}),
	}
	cmd.Flags().IntVar(&n, "limit", 10, "how many")
	return cmd
}

func productCmd() *cobra.Command {
	var desc bool
	cmd := &cobra.Command{
		Use:   "product <sku>",
		Short: "One product: price, unit price, brand, category, link",
		Args:  cobra.ExactArgs(1),
		RunE: run(func(a *app, args []string) error {
			sku := args[0]
			path := "/product/details/" // the signed-out page's call
			if a.sess != nil {
				path = "/product/detail/"
			}
			var d struct {
				Products rec `json:"products"`
			}
			raw, err := a.client.Get(a.ctx, path+api.Seg(sku), &d)
			if err != nil {
				return err
			}
			var description struct {
				Description string `json:"description"`
				Note        string `json:"note"`
			}
			if desc {
				if _, err := a.client.Get(a.ctx, "/product/description/"+api.Seg(sku), &description); err != nil {
					return err
				}
			}
			if flagJSON {
				return a.printJSON(raw)
			}
			p := d.Products
			if p == nil || p.str("skucd") == "" {
				return fmt.Errorf("no product %s", sku)
			}
			tw := newTable(a.out)
			row := func(k, v string) {
				if v != "" {
					fmt.Fprintf(tw, "%s\t%s\n", k, v)
				}
			}
			row("Product", p.str("title"))
			row("SKU", p.str("skucd"))
			row("Brand", p.str("brandnm"))
			row("Detail", firstNonEmpty(p.str("back"), p.str("feature")))
			row("Price", priceText(p.num("price"), p.num("currentprice"), p.num("discountprice"), p.num("salepercent")))
			if kg := perKg(p); kg > 0 {
				row("Sold by weight", firstNonEmpty(p.str("pricetag"), "?")+" portion, "+tugrik(kg)+"/kg")
			} else if u := p.num("currentunitprice", "unitprice"); u > 0 {
				row("Unit price", tugrik(u)+" / "+firstNonEmpty(p.str("measure"), "unit"))
			}
			if s, e := p.str("sdate"), p.str("edate"); e != "" {
				row("Sale", strings.TrimSpace(s+" → "+e))
			}
			row("Category", p.str("catid"))
			row("Link", siteURL+"/productdetail/"+p.str("skucd"))
			if desc {
				text := stripTags(description.Description)
				if text == "" {
					if imgs := imageLinks(description.Description); len(imgs) > 0 {
						text = fmt.Sprintf("pictures only: %s", strings.Join(imgs, " "))
					} else {
						text = "(none)"
					}
				}
				row("Description", truncate(text, 600))
				row("Note", truncate(stripTags(description.Note), 300))
			}
			return tw.Flush()
		}),
	}
	cmd.Flags().BoolVar(&desc, "desc", false, "also fetch the description")
	return cmd
}

var imgSrc = regexp.MustCompile(`<img[^>]+src="([^"]+)"`)

func imageLinks(html string) []string {
	var out []string
	for _, m := range imgSrc.FindAllStringSubmatch(html, -1) {
		out = append(out, m[1])
	}
	return out
}

func stripTags(s string) string {
	var b strings.Builder
	in := false
	for _, r := range s {
		switch {
		case r == '<':
			in = true
		case r == '>':
			in = false
			b.WriteRune(' ')
		case !in:
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

type category struct {
	ID       float64 `json:"id"`
	Name     string  `json:"name"`
	ParentID float64 `json:"parentid"`
	Level    float64 `json:"lvl"`
	Order    int     `json:"orders"`
}

func categoriesCmd() *cobra.Command {
	var parent int64
	var flat bool
	cmd := &cobra.Command{
		Use:   "categories",
		Short: "The category tree (ids for `search --cat`)",
		Example: `  emartmallctl categories
  emartmallctl categories --parent 45
  emartmallctl categories --flat | grep -i нунтаг`,
		RunE: run(func(a *app, args []string) error {
			var cats []category
			raw, err := a.client.Get(a.ctx, "/category/menu", &cats)
			if err != nil {
				return err
			}
			if flagJSON {
				return a.printJSON(raw)
			}
			children := map[int64][]category{}
			known := map[int64]bool{}
			for _, c := range cats {
				known[int64(c.ID)] = true
			}
			for _, c := range cats {
				p := int64(c.ParentID)
				if !known[p] {
					p = 0 // top level
				}
				children[p] = append(children[p], c)
			}
			for k := range children {
				sort.SliceStable(children[k], func(i, j int) bool { return children[k][i].Order < children[k][j].Order })
			}
			if flat {
				sort.Slice(cats, func(i, j int) bool { return cats[i].ID < cats[j].ID })
				tw := newTable(a.out)
				for _, c := range cats {
					fmt.Fprintf(tw, "%.0f\t%s\t%.0f\n", c.ID, c.Name, c.ParentID)
				}
				return tw.Flush()
			}
			var walk func(id int64, depth int)
			walk = func(id int64, depth int) {
				for _, c := range children[id] {
					fmt.Fprintf(a.out, "%s%-5.0f %s\n", strings.Repeat("  ", depth), c.ID, c.Name)
					walk(int64(c.ID), depth+1)
				}
			}
			if parent != 0 && !known[parent] {
				return fmt.Errorf("no category %d", parent)
			}
			walk(parent, 0)
			return nil
		}),
	}
	cmd.Flags().Int64Var(&parent, "parent", 0, "show only under this category")
	cmd.Flags().BoolVar(&flat, "flat", false, "one line per category: id, name, parent id")
	return cmd
}

// listingCmd is the discount and new-product pages: GET {path}/{jumcd}/{start}/{n}/{order}.
// jumcd 99 is what the site sends for "all".
func listingCmd(name, short, path, defOrder string) *cobra.Command {
	var limit, page int
	var order string
	cmd := &cobra.Command{
		Use:   name,
		Short: short,
		RunE: run(func(a *app, args []string) error {
			if limit < 1 || limit > 100 || page < 1 {
				return fmt.Errorf("--limit is 1-100 and --page starts at 1")
			}
			col, ok := map[string]string{"new": "date_desc", "price": "price_asc", "price-desc": "price_desc", "rating": "rate_desc"}[order]
			if !ok {
				return fmt.Errorf("unknown --sort %q (new, price, price-desc, rating)", order)
			}
			url := fmt.Sprintf("%s/99/%d/%d/%s", path, (page-1)*limit, limit, col)
			raw, err := a.client.Get(a.ctx, url, nil)
			if err != nil {
				return err
			}
			if flagJSON {
				return a.printJSON(raw)
			}
			rows := records(raw, "product", "products")
			tw := newTable(a.out)
			fmt.Fprintln(tw, "SKU\tPRICE\tPRODUCT\tDETAIL")
			for _, r := range rows {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.str("skucd"),
					priceText(r.num("price"), r.num("currentprice"), r.num("discountprice"), r.num("salepercent")),
					truncate(r.str("title"), 50), truncate(r.str("feature", "back"), 40))
			}
			return tw.Flush()
		}),
	}
	cmd.Flags().IntVar(&limit, "limit", 20, "results per page (1-100)")
	cmd.Flags().IntVar(&page, "page", 1, "page number")
	cmd.Flags().StringVar(&order, "sort", map[string]string{"date_desc": "new"}[defOrder], "order: new, price, price-desc, rating")
	return cmd
}

func storesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stores",
		Short: "Stores you can pick with --store",
		RunE: run(func(a *app, args []string) error {
			var rows []struct {
				Code string `json:"code"`
				Name string `json:"name"`
			}
			raw, err := a.client.Get(a.ctx, "/customer/store", &rows)
			if err != nil {
				return err
			}
			if flagJSON {
				return a.printJSON(raw)
			}
			tw := newTable(a.out)
			for _, r := range rows {
				fmt.Fprintf(tw, "%s\t%s\n", r.Code, r.Name)
			}
			return tw.Flush()
		}),
	}
}

// apiCmd reaches any GET path, for what has no command yet. Writes are not
// offered here, and blocked paths stay blocked.
func apiCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "api <path>",
		Short:   "GET any API path and print its data as JSON (read-only)",
		Example: "  emartmallctl api /banner/homepage\n  emartmallctl api /product/rate/4810268059131",
		Args:    cobra.ExactArgs(1),
		RunE: run(func(a *app, args []string) error {
			raw, err := a.client.Get(a.ctx, args[0], nil)
			if err != nil {
				return err
			}
			return a.printJSON(raw)
		}),
	}
}

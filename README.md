# emartmallctl

**A command line for [emartmall.mn](https://www.emartmall.mn), Emart Mongolia's online store.**
Search products and compare prices, see what is on sale, and manage your cart, wishlist and past orders
from the terminal or a script.

```console
$ emartmallctl search төмс --cat 17 --sort price
11 products, 2,350₮ – 7,980₮ (page 1)

SKU            PRICE   PRODUCT                 DETAIL
8656000063570  2,350₮  Амтат төмс              450гр савлагаатай
8656000564015  7,980₮  Төмс савлагаатай        2кг савлагаатай
…

$ emartmallctl cart add 8850124025685 --qty 2
SKU            QTY  PRICE                       SUBTOTAL  PRODUCT
8850124025685  2    9,080₮ (was 10,680₮, -15%)  18,160₮   Кофены сүү Nestle
                                                18,160₮   total before delivery
                                                3,200₮    saved by sales
```

> **Unofficial.** emartmallctl is not made by, affiliated with or endorsed by Emart or E-Mart Mongolia.
> It uses the same JSON API as the emartmall.mn website, which is undocumented and can change at any
> time. Use it for your own account, at a human pace, and within the site's terms.

**It never buys anything.** There is no command to check out, pay or place an order, and the client
refuses checkout, payment, card and password endpoints before a request is sent, including through
the raw `api` command. You finish an order on the website or the app yourself.

## Install

With Go 1.27 or newer:

```sh
go install github.com/orshih6/emartmallctl/cmd/emartmallctl@latest
```

Or from a clone: `make build` (binary in `bin/`) or `make install`.
It runs on macOS, Linux and Windows.

## Without an account

| Command | What it does |
|---|---|
| `search <words>` | Search. `--sort relevance\|price\|price-desc\|updated\|rating`, `--min`/`--max` (₮), `--brand ID`, `--limit`, `--page`, `--facets` (brands and categories in the results, with ids) |
| `search --cat ID` | Browse a category |
| `suggest <word>` | Search words the site suggests, with product counts |
| `product <sku>` | Price (and the old price when on sale), unit or per-kg price, brand, link. `--desc` adds the description |
| `categories` | The category tree; `--parent ID`, `--flat` |
| `discounts`, `new` | Products on sale, new products; `--sort`, `--limit`, `--page` |
| `stores` | Store codes for `--store` |
| `api <path>` | GET any API path and print its data as JSON (read-only) |

## With your account

```sh
emartmallctl login          # asks for your emartmall.mn email and password
```

Only the session token is saved, never the password: in `emartmallctl/session.json` under your user
config folder (`~/Library/Application Support` on macOS, `~/.config` on Linux, `%AppData%` on
Windows), readable only by you. `EMARTMALLCTL_HOME` moves it. For scripts, `EMARTMALL_EMAIL` and
`EMARTMALL_PASSWORD` are read if set. An account made with Google or Facebook needs a password set on
the website first.

| Command | What it does |
|---|---|
| `whoami` | Who is signed in, checked against the site |
| `cart` | The cart with sale prices, subtotals and what the sales save you |
| `cart add <sku> [--qty N]` | Add to the cart (adds to what is already there) |
| `cart set <sku> <qty>` | Set the quantity |
| `cart remove <sku>` | Take a product out |
| `cart clear --yes` | Empty the cart |
| `wishlist`, `wishlist add <sku>`, `wishlist remove <sku>` | Saved products |
| `orders [--pending]` | Your orders |
| `orders show <id>` | One order: items, discount, delivery fee, total |
| `addresses` | Saved delivery addresses |
| `viewed` | Products you looked at recently |
| `logout` | Sign out and delete the saved token |

Every command takes `--json` to print the site's own data instead of a table, for `jq` and scripts.

## As an MCP server (Claude Code and other assistants)

`emartmallctl mcp` serves the same features as [Model Context Protocol](https://modelcontextprotocol.io)
tools, signed in with the saved login (signed out, only the public tools work):

```sh
claude mcp add emartmall -- emartmallctl mcp               # cart and wishlist changes allowed
claude mcp add emartmall -- emartmallctl mcp --read-only   # no tool that changes anything
```

Read: `search_products`, `suggest_words`, `get_product`, `list_categories`, `list_discounts`,
`list_new_products`, `list_stores`; signed in: `view_cart`, `my_wishlist`, `recently_viewed`,
`my_orders`, `get_order`, `my_addresses`.
Writes: `cart_add`, `cart_set`, `cart_remove`, `cart_clear`, `wishlist_add`, `wishlist_remove`. Without
`confirm=true` they change nothing and return a preview for you to approve. There is no tool that
checks out or pays.

**Over HTTP.** `--http ADDR` serves streamable HTTP at `/mcp` instead of stdio. Every request needs
`Authorization: Bearer <token>`, where the token is `EMARTMALLCTL_MCP_TOKEN` (at least 16 characters;
it refuses to start without one). `GET /healthz` answers `ok` without a token.

```sh
export EMARTMALLCTL_MCP_TOKEN=$(openssl rand -hex 24)
emartmallctl mcp --http 127.0.0.1:8811
claude mcp add --transport http emartmall http://127.0.0.1:8811/mcp \
  --header "Authorization: Bearer $EMARTMALLCTL_MCP_TOKEN"
```

A container image runs exactly that on port 8811:

```sh
docker run -e EMARTMALLCTL_MCP_TOKEN=... -p 8811:8811 \
  -v emartmallctl:/home/nonroot/.config/emartmallctl ghcr.io/orshih6/emartmallctl
```

Its session file is `/home/nonroot/.config/emartmallctl/session.json`; mount a volume there to keep a
sign-in. Serve it behind TLS when it is not on localhost: the bearer token is the only protection.

## Good to know

- **Which store.** Signed in, every command uses the store of your main delivery address, as the
  website does, so you only see what can be delivered to you. `--store all` shows every store;
  `stores` lists the codes.
- **Products sold by weight** (loose fruit and vegetables) come in fixed portions. "550гр portion,
  9,900₮/kg" means one piece is about 550 g and costs about 5,445₮. Quantities are whole portions.
- **Refusals are explained**: "not enough in stock, 67 left". The site often reports no online stock for
  loose produce even when search lists it.
- **Writes are not retried.** If the connection drops during `cart add`, check `cart` before trying again.

Exit statuses for scripts: `0` ok, `1` usage error, `3` not signed in or session expired, `4` the site
refused, `5` the site could not be reached, `6` blocked endpoint, `130` interrupted.

## Development

```sh
make check    # gofmt, go vet, tests with -race
make build
```

The tests run every command against a local fake server and never contact emartmall.mn.
`CLAUDE.md` records the invariants and what is known about the API (paths, field names, quirks).
Issues and pull requests are welcome; a new command must not create a way to check out or pay.

## License

[MIT](LICENSE)

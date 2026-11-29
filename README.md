# emartmallctl

A command line for [emartmall.mn](https://www.emartmall.mn): search products, read prices and
discounts, browse categories, and manage your cart, wishlist and orders.

**It never places an order or pays.** Checkout, payment, card and password paths are refused inside
the client before anything is sent, including through `emartmallctl api`.

```bash
make build            # → bin/emartmallctl
make install          # → $GOBIN
```

## Without signing in

| Command | What it does |
|---|---|
| `search <words>` | Search. `--sort relevance\|price\|price-desc\|updated\|rating`, `--min/--max ₮`, `--brand ID`, `--limit`, `--page`, `--facets` (brands and categories in the results) |
| `search --cat ID` | Browse a category |
| `suggest <word>` | Search words the site suggests, with product counts |
| `product <sku>` | Price (and the old price when discounted), unit price, brand, link. `--desc` adds the description |
| `categories` | Category tree; `--parent ID`, `--flat` |
| `discounts`, `new` | Products on sale / new products; `--sort`, `--limit`, `--page` |
| `stores` | Store codes for `--store` (NoBrand is `51`) |
| `api <path>` | GET any API path, print its data as JSON |

## Signed in

`emartmallctl login` asks for email and password (or reads `EMARTMALL_EMAIL` / `EMARTMALL_PASSWORD`).
Only the token is kept, in `~/Library/Application Support/emartmallctl/session.json` (mode 0600;
`EMARTMALLCTL_HOME` overrides the folder).

| Command | What it does |
|---|---|
| `whoami` | Who is signed in, checked against the API |
| `cart` | The cart with subtotals |
| `cart add <sku> [--qty N]` / `cart set <sku> <qty>` / `cart remove <sku>` / `cart clear --yes` | Change the cart |
| `wishlist`, `wishlist add <sku>`, `wishlist remove <sku>` | Saved products |
| `orders [--pending]`, `orders show <id>` | Past orders, one order with its products |
| `addresses` | Saved delivery addresses |
| `viewed` | Recently viewed products |
| `logout` | Sign out and delete the token |

Every command takes `--json` for the API's own data.

**Which store.** Signed in, every command uses the store of your main delivery address, like the website
(it is looked up once and kept in the session). That hides products your store does not carry:
`--store all` shows every store, `--store 51` NoBrand.

**Products sold by weight** (loose fruit and vegetables) come in fixed portions: "550гр portion,
9,900₮/kg" means one piece is about 550 g and costs 5,445₮. Quantities are whole portions.

**Refusals** are explained in words: "not enough in stock, 67 left". Emart often reports zero online stock
for loose produce even when search lists it as available.

Exit statuses: `3` not signed in / session expired, `4` the API refused, `5` the site could not be reached, `6` blocked path, `130` interrupted.

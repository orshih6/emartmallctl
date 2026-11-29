# CLAUDE.md

Go + cobra CLI for emartmall.mn. Commands are in `README.md`. `internal/api` is the HTTP client,
`internal/session` the saved token, `internal/cli` the commands. `make check && make build` before
finishing; tests use a local fake server and never contact Emart.

## Invariants

- **Never buys.** `api.Forbidden` blocks checkout, payment, bank, card, loyalty and password paths
  inside `Client.Do`, so no command and no `emartmallctl api` call can reach them. Do not add a command
  that confirms a cart, picks a payment type or creates an invoice. Adding to the cart is allowed;
  confirming it is not. `TestForbidden` / `TestBlockedPathIsNeverSent` hold this.
- `emartmallctl api` is GET only.
- The password is never written anywhere: only the token goes to `session.json` (0600 in a 0700 dir).
  `EMARTMALL_API_URL` comes only from the real environment, so no file can send the token elsewhere.
- Writes (cart, wishlist) are never retried: an answer that never came may still have changed the cart.
- No real account data (names, addresses, orders) in tests or docs.

## Things that are true of the API

Learned from the site's JS bundle (`www.emartmall.mn/static/js/main.*.js`) and live calls, 2026-11-29:

- Base `https://restapi.emartmall.mn:10443/mn/api`. Every answer is
  `{"success":bool,"message":..,"data":..,"code":..}`; 401/403 means signed out.
- Headers the site sends: `Authorization: Bearer <token>` (even empty), `x-store-x` (store code),
  `x-stcd-x` (store type).
- Login: `POST /login/userlogin` `{email,password,addProductList:[],addMerchantProductList:[]}` →
  `data.info.access_token`, `data.info.customerInfo`.
- Search: `POST /search/elastic` with the search page's body (`value`, `catId`, `orderColumn`,
  `startsWith`, `rowCount`, ...). The older body with `keyword`/`keywordid` is silently ignored and
  returns everything. Sort columns: `currentprice_asc|desc`, `date_desc`, `rate_desc`.
  `aggregations.brands.buckets.buckets[]` but `aggregations.categories.buckets[]` (one level less,
  children nested). Bucket keys are `id&&name&&name_en&&image`.
- Cart: `POST /basket/add/{sku}/{qty}/{iscart}?skuseq=null`: `iscart=0` adds to the quantity,
  `1` sets it. `DELETE /basket/delete/{sku}/?skuseq=null`, `DELETE /basket/clear`.
- Wishlist: `POST /customer/wishlist/{sku}/0`, `DELETE /customer/wishlist/{sku}`.
- Orders: `GET /order/all`, `/order/pending`, `/order/detail/{id}` → `{info, items}`.
- `/category/products/...` returns nothing; browse with search `catId` instead.
- Names: `firstname` and `lastname` often both hold the full name (`fullName` handles it).
- Search sorts: `orderColumn` `date_desc` is ignored by `/search/elastic`; `updateddate_desc` works
  (last changed first, hence `--sort updated`). The discount/new listings do take `date_desc`.
- `/customer/store` gives Emart's code as `03` signed out and the address's sector (e.g. `07`) signed in.
- A refused cart add has `message:null` and a `code` plus `data.values` `[sku, name, qty]`. Code `200` is
  "out of stock", even for products search marks `isavailable`. Texts are in `api.codeMessages`.

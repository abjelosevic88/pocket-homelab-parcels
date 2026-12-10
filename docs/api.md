# API

JSON over HTTP at `/api/v1`. Authenticate with the session cookie, a personal token (`Authorization: Bearer ppc_…`, Settings → API & shortcuts), a Pocket Core device or user token, or a Pocket Core app-link token. Everything is per person: another person's ids answer 404. Money is in **minor units** (cents) of the parcel's `currency`; dates are `YYYY-MM-DD`, times RFC 3339. PUT bodies are partial: only the keys you send change.

Statuses: `pending` (nothing heard yet), `info_received` (label created), `in_transit`, `out_for_delivery`, `pickup` (waiting at a post office or locker), `delivered`, `exception` (a failed attempt, customs, damage), `returned` (going back to the sender), `expired` (tracking gave up).

## Overview

| Route | What |
|---|---|
| `GET /overview` | The home screen: `needs_you` (out for delivery, ready to pick up, arriving today), `on_the_way`, `problems` (exception or no news for `stale_days`), `returns`, `recent` (delivered in the last ten days), `finds` (shipping emails waiting), `counts`, `tracking {cainiao, seventeen}` |
| `GET /summary` | The short version Pocket AI reads: `parcels {today, pickup, problems, on_the_way, returns_due (≤7 days), delivered_today}` with `counts` (plus `emails_to_check`) |
| `GET /day/{date}` | One day for a journal (Pocket Day): `delivered`, `sent` (outgoing), `added`, `expected` and `steps` (every tracking step that day, with the parcel's title) |
| `GET /search?q&limit` | Parcels by name, tracking number, shop, order number, recipient or latest step |
| `GET /stats?months=12` | Per month (parcels, delivered, average days on the way), top shops and carriers, `spent` and `extra` per currency, `avg_days` |
| `GET /shops` | Shops ordered from, most used first (suggestions) |
| `GET /carriers` | Carriers known by name (`key`, `name`, `country`, `cainiao`), national posts after the companies |
| `POST /detect {number}` | What Parcels makes of a number: `number` (normalized), `valid`, `carrier`, `carrier_name`, `tracking_url`, `check_with` (`17track`, `cainiao` or "" = only email and by hand), `existing_id` when already followed |

## Parcels

| Route | What |
|---|---|
| `GET /parcels?view&q&shop&carrier&direction&status&whose&limit&offset` | `{parcels, total, shared}`. Parcels other people share with you come too, with `shared_by` (their name); `whose`: `mine` or `shared` narrows it, `shared` says someone shares with you. `view`: `active` (default; what needs you first, then soonest expected), `delivered`, `archived`, `returns` (a return deadline and not kept or sent back), `problems`, `all` |
| `POST /parcels` | `tracking_number` (spaces and dashes are fine) and/or `title` (one of the two is required), `carrier` (guessed from the number when left out), `direction` (`in`/`out`), `shop`, `order_number`, `ordered_on`, `price`, `extra_cost`, `currency`, `expected_on`, `expected_until`, `return_by`, `return_state`, `notes`, `contact_id`/`contact_name`, `wish_id`, `money_tx_id`, `mail_message_id`, `private` (kept out of sharing), `external_id` (another app sending the same `external_id` again gets the first parcel back) → the parcel, 201. A number already followed → 409 `{error, id}` |
| `GET /parcels/{id}` | The parcel with `events` (newest first), `attachments`, `carrier_name`, `status_label`, `tracking_url` (the carrier's page, else 17TRACK's), `can_check`, `arrives_in` (days), `stale`, and the pages it links to in the other apps (`mail_url`, `wish_url`, `money_url`, `extra_url`, `item_url`, `task_url`, `return_task_url`, `contact_url`) |
| `PUT /parcels/{id}` | Any field above, plus `status` (by hand), `archived`. An expected day typed here is kept: a carrier's estimate no longer replaces it |
| `DELETE /parcels/{id}` | With its timeline and papers; its calendar events go too |
| `POST /parcels/{id}/check` | Ask the tracking service now → `{parcel, changed, error?}` |
| `POST /parcels/{id}/delivered {at?}` | "It's here": delivered now (or at `at`) |
| `GET /parcels/{id}/events`, `POST /parcels/{id}/events` | The timeline; add a step `{description, status?, at?, location?}` (status guessed from the words when left out) |
| `DELETE /events/{id}` | Only steps added by hand |
| `POST /attachments`, `DELETE /attachments/{id}` | `{parcel_id, kind: document|url, ref (Pocket Documents id) or url, title}` |

Tracking: with a 17TRACK key (Settings → Tracking, per person) every number is registered once with 17TRACK (one unit of its quota) and read from then on; without one, AliExpress / Cainiao numbers (and China, Hong Kong, Singapore and Malaysia post numbers) are read from Cainiao's public tracking. Checks come round by status: out for delivery every 30 minutes, on the way every 2 hours, otherwise every 3–4 hours, once a day for a number nobody has heard of in a month.

## Shipping emails (Pocket Mail)

| Route | What |
|---|---|
| `GET /finds?state=new|added|updated|dismissed|all` | Emails that named a tracking number: `tracking_number`, `carrier`, `shop`, `order_number`, `title`, `status_hint`, `mail_url` |
| `POST /finds/{id}/add {title?, shop?}` | Follow it → the parcel, 201 |
| `POST /finds/{id}/dismiss` | Not a parcel to follow |
| `POST /mail/scan` | Look through new email now → `{ok, result: {read, found, added, updated}}` |

Every half hour Parcels reads the new receipts and updates in Pocket Mail (and searches for "tracking", "shipped", "pošiljka"). Numbers are found by their shape (UPU `RR123456785CN`, UPS `1Z…`, Cainiao `LP…`, DHL `JJD…`…), right after a tracking word in several languages, or in a carrier's tracking link; the person's AI reads only shipping emails the patterns found nothing in, and a number it gives that is not in the email is dropped. The half-hourly scan is something Parcels does by itself, so Pocket AI (0.155+) runs that AI only on the person's Anthropic API key (Pocket AI → Settings → App defaults); without one the emails that need AI wait unread until a key is added or the person presses "Look through my email now", and Settings → Email says so. `GET /ai/status` also answers `api_key` and `setup_url`. An email about a parcel already followed ("delivered", "ready for pick-up") becomes a step in its timeline. An email naming the order number of a parcel that has no tracking number yet (an AliExpress order brought in from the orders page) gives it that number.

## AliExpress orders

| Call | What it does |
|---|---|
| `POST /import/aliexpress/read {orders?, tracking?, text?, url?, cards?}` | Says what importing the orders would do; nothing is saved. `orders` are the orders as the AliExpress page holds them (`{order_number, title, items, store, total, currency, day, date, ordered_ms}`), `tracking` is what AliExpress answered about each one's packages (`{order_number, packages: [{number, service, events: [{ms, text, place}]}], error?}`). Without `orders`, the page's `text` (and `url`, `cards`) is read by shape. → `{orders: [{order_number, title, store, ordered_on, price, currency, tracking_number, service, package, packages, events, action: add\|update\|same, tick, why, status, status_text, status_at, parcel_id, wants_tracking, fills, track_error}], seen, follows}`. `wants_tracking` is set only for orders that may still be on their way and for parcels still waiting for a number (each question is a request to AliExpress); `fills` marks an update that gives a waiting parcel its tracking number, which the page applies without asking; `track_error` is AliExpress's reason when it refused to answer for the order |
| `POST /import/aliexpress {orders}` | Adds and updates the orders sent back from `/read` → `{added, updated, unchanged, skipped, parcels}` |

AliExpress gives buyers no API, so the orders come from the person's own browser. The bookmark on the Import AliExpress orders page is a few fixed lines: it opens Parcels and runs the reader Parcels sends back (`web/src/aliexpress/agent.js`), so the reader is always current and the bookmark is dragged once. The reader takes what is data, never what is wording:

- **The orders**: the objects AliExpress's own page renders its order cards from (order number, item names, store, total), read out of the page's component tree; without those, order numbers by their shape (15 to 19 digits, or `orderId=` in a link).
- **Tracking numbers**: asked of AliExpress the way its own pages ask (`mtop.ae.ld.querydetail`, else `mtop.aliexpress.trade.buyer.order.detail`), one order at a time, at most 60 a click; it stops at once when AliExpress says the person is signed out or wants them to prove they are a person.
- **The day of the order**: read in the browser, which knows every language's month names.

What each order holds (its lines: name, variant, quantity, price, picture, link) is kept as the parcel's items (`items` on `GET /parcels/{id}`, in the JSON export too). Several orders AliExpress sends under one tracking number are one parcel holding the items of each. From a pasted page (no lines) each order is one item: its name, store and price. Each item also carries the `service` its package travels with. `price` is the item's price as AliExpress lists it, before coupons; `order_paid` is what its whole order cost after them (the parcel's price is the sum of its orders). For orders of several items the page also asks AliExpress's order details (rows with `wants_prices`); the reader takes the money field of each line whose values add up to the order's total, and sends `lines_paid: [{product_id, sku_id, paid}]` with that order's answer (`prices_only` when no tracking was asked). Each item then has `paid`, what its line cost after coupons. The report from **Copy what Parcels got** lists the fields found (`line_prices`). The import never writes the parcel's `notes`: they are yours alone (notes that older versions filled with the store and shipping service are cleared the next time the order is read).

Where a parcel is comes from the carrier, not from AliExpress's words for it: an order with a tracking number is followed like any parcel; one the carrier says has arrived is offered unticked and, when ticked, added as arrived with its journey; one without a number is offered when it was ordered in the last 30 days. When the carrier knows nothing about a number, the steps AliExpress itself lists are shown until it does. An order with several packages becomes one parcel per package (the price on the first). Only order numbers, names, prices and tracking numbers leave AliExpress, and only to this Parcels; the password and cookies stay there. Pasting a page works too (order and tracking numbers are found by shape).

## The other Pocket apps

| Route | What |
|---|---|
| `POST /parcels/{id}/wish {wish_id, mark_bought?}` | Link the wish it is (Pocket Wishlist); marks it bought there unless `mark_bought: false` or the setting is off. `wish_id: 0` unlinks |
| `POST /parcels/{id}/money {tx_id}` | Link the payment (Pocket Money; fills the price when empty). `{tx_id: 0}` unlinks. `{book_extra: true, account_id?, category_id?}` books `extra_cost` (customs, postage) as an expense |
| `POST /parcels/{id}/inventory {location?}` | Put what arrived on the shelves (Pocket Inventory) |
| `POST /parcels/{id}/task {kind: pickup|return}` | "Pick up …" (due today) or "Send back …" (due the day before the deadline) in Pocket Tasks |
| `GET /links/wishlist?q`, `/links/money/transactions?q&near=YYYY-MM-DD`, `/links/money/accounts`, `/links/money/categories?account_id`, `/links/calendar/calendars`, `/links/contacts?q`, `/links/documents?q` | Pickers: `{connected, items, detail?}` |
| `POST /links/calendar/sync` | Put expected delivery days (and return deadlines) on the calendar now |

Automatic, per person (Settings): a pick-up task when a parcel waits at a pick-up point, a send-back task when you choose to send one back, the delivered parcel on the shelves, the wish marked bought when a parcel is linked to it, delivery days and return deadlines as all-day events in Pocket Calendar.

## Pocket Core app links

Offers `parcels:read` (`GET /auth/me`, `/overview`, `/summary`, `/parcels`, `/parcels/{id}`, `/parcels/{id}/events`, `/search`, `/shops`, `/carriers`, `/stats`, `/day/{date}`, `POST /detect`) and `parcels:write` (`POST /parcels`, `PUT|DELETE /parcels/{id}`, `POST /parcels/{id}/events|check`). An app may change, remove or add steps only to parcels it added itself (`source` = its slug).

For Pocket Search, Pocket Day and Pocket Hub it also offers the capabilities below (`docs/capabilities.md` in Pocket Core), each opening only its own route; `parcels:read` and `parcels:write` do not open them:

| Route | Scope | What it answers |
|---|---|---|
| `GET /pocket/search?q&limit` | `pocket:search` | Parcels by name, shop, carrier, tracking number, notes (and what `/search` finds); `kind` is `delivery` or `sent`, the snippet is the status, the carrier and the last step with its day, `url` is `/parcels/{id}` |
| `GET /pocket/day/{date}?tz` | `pocket:day` | What was delivered (done), sent and expected that day, and the steps of the others ("Out for delivery", "At customs"); "1 parcel delivered, 1 expected" |
| `GET /pocket/widget` | `pocket:widget` | Out for delivery, ready to pick up and arriving today first, then problems and parcels with no news for a while, then the rest on its way; "1 out for delivery, 3 on the way". Only what Parcels already keeps: it never asks a carrier or a tracking service |
| `POST /pocket/capture {request_id, kind: parcel, title?, text}` | `pocket:capture` | A line with a tracking number becomes a parcel to follow, the rest of the line its name: added as by `POST /parcels` (carrier guessed, first check with the tracking service in the background), as the person's own. A line without a number, or a number already followed, is refused with a sentence; the same `request_id` answers the same parcel |
| `GET /pocket/waiting?limit` | `pocket:waiting` | What waits for the person, for Pocket Hub's "Needs you" list: shipping emails found in their mail that wait for Add or Ignore (kind `email`, newest first; the summary's `emails_to_check`), then parcels at a pick-up point (`pickup`; the summary's `pickup`), then parcels with a problem or no news for a while (`problem`; the summary's `problems`). `total` counts all of them. Only the person's own: a parcel someone shares with them is not listed. An email's `text` is its subject, tracking number, order number and what it says about the parcel, never the email itself |
| `POST /pocket/waiting {request_id, kind, id, action}` | `pocket:decide` | One of the app's own buttons on one waiting item: `email` takes `add` (Track it: the parcel is followed, as `POST /finds/{id}/add`; a number followed already gets the email instead of a second parcel) or `dismiss` (Not a parcel, as `POST /finds/{id}/dismiss`); `pickup` takes `delivered` (Picked up) and `problem` takes `delivered` (It's here) or `archive`, as `POST /parcels/{id}/delivered` and `PUT /parcels/{id} {archived: true}`. Nothing is deleted. An item that is not the person's or no longer waits answers 404; the same `request_id` answers the same and acts once |
| `GET /pocket/records` | `pocket:records` | For Pocket Insights: every parcel of the person cut down to listed fields only (name, carrier, shop, direction, status, ordered, shipped, expected and delivered dates, price and extra cost in cents with their currency, return state, how many tracking steps, ids of linked Money, Wishlist, Inventory, Contacts, Tasks and Mail records). Never tracking or order numbers, the carrier's status text or locations, notes, papers or links. The allowlist is in `meta.fields`; that scope opens nothing else, and `move:export` does not open this route |

Uses Pocket Mail `mail:read`, Pocket Money `accounts:read transactions:read transactions:write`, Pocket Wishlist `wishes:read wishes:write`, Pocket Inventory `items:read items:write`, Pocket Calendar `calendar:read calendar:write`, Pocket Tasks `tasks:write`, Pocket Contacts `contacts:read`, Pocket Documents `documents:read`, and Pocket AI for inference.

Events on the Core bus (each with `user_email`, `parcel_id`, `title`, `tracking_number`, `carrier`, `shop`, `status`, `status_label`, `latest`, `location`, `expected_on`, `url`): `parcels.added`, `parcels.status_changed` (+ `previous_status`, `source`), `parcels.out_for_delivery`, `parcels.ready_for_pickup`, `parcels.delivered`, `parcels.problem`, `parcels.return_due` (`return_by`, `days_left`), `parcels.found_in_mail` (`count`).

## Sharing

`GET /sharing` → `{share_with, share_prices, notify_shared, choices: [{value, label, detail}], sees_mine: [names], shared_with_me: [{name, on_the_way, prices}], private, core}`. `PUT /sharing {share_with?, share_prices?, notify_shared?}`: `share_with` is one of the `choices` — `""` nobody, `household` (everyone at home: with Pocket Core everyone on the box, without it everyone on this Parcels), `space:<n>` (a Pocket Core space you are in), `user:<id>` (one person, without Pocket Core). All your parcels reach them except the ones with `private: true`. On a parcel shared with you, `GET /parcels/{id}`, `/events`, `POST /check` and `POST /delivered` work (the owner gets a push); everything else answers 404. Shared views leave out the owner's links to other apps and papers, and prices unless `share_prices`. A tracking number you follow yourself shows once, as yours. Exports, Pocket Day, stats and returns stay your own; `/overview`, `/summary`, `/search` and Pocket Search / the Hub widget include shared parcels. Your own parcel's page lists `shared_with`.

## Settings, data

`GET/PUT /settings`, `GET /settings/system`, `POST /integrations/test {which}` (an app slug, `17track` — answers the quota left —, `cainiao`, `openai`, `notify`), `POST /notify/test`, `POST /notify/check` (send today's reminders now), `GET/POST/DELETE /tokens`, `GET /backup` (admin), `GET /export.json`, `GET /export.csv` (one row per parcel), `POST /import` (an export; importing the same file twice adds nothing), `GET /pocket/portable` (Pocket Move can copy your parcels out and bring them in: `move:export` / `move:import` links). Health: `GET /healthz`, `/readyz`, `/metrics`.

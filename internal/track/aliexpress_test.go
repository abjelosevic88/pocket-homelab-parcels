package track

import "testing"

const aliOrdersEN = `AliExpress
Orders
View all
To pay
To ship
Shipped
Processed
Awaiting delivery
Order date: Nov 12, 2026
Order ID: 8187654321098765
Copy
Order details
Baseus Official Store >
USB C Cable 100W Fast Charging Type C to Type C Cable for MacBook iPad
€4.21
x2
Total:€8.42
Track order
Confirm received
More
Awaiting shipment
Order date: Nov 20, 2026
Order ID: 8188000011112222
Copy
Order details
Lixada Outdoor Store
Camping Lantern Rechargeable LED 3 Modes
€1,234.50
x1
Total:€1,234.50
Contact seller
Completed
Order date: Oct 30, 2026
Order ID: 3036123456789012
Copy
Order details
UGREEN Official Store
UGREEN USB C Hub 6 in 1 with 4K HDMI
€23.50
x1
Total:€23.50
Add to cart
Delete
Closed
Order date: Oct 2, 2026
Order ID: 3035999988887777
Copy
Phone case for iPhone 15 Pro, clear
€1.99
x1
Total:€1.99
`

func TestReadAliExpressOrdersPageEN(t *testing.T) {
	got := ReadAliExpress(aliOrdersEN, "https://www.aliexpress.com/p/order/index.html", nil)
	if len(got) != 4 {
		t.Fatalf("want 4 orders, got %d: %+v", len(got), got)
	}
	o := got[0]
	if o.Order != "8187654321098765" || o.Status != StatusInTransit || o.OrderedOn != "2026-11-12" || o.Closed {
		t.Errorf("first order: %+v", o)
	}
	if o.Price == nil || *o.Price != 842 || o.Currency != "EUR" {
		t.Errorf("first order total: %v %s", o.Price, o.Currency)
	}
	if o.Store != "Baseus Official Store" {
		t.Errorf("store: %q", o.Store)
	}
	if o.Title != "USB C Cable 100W Fast Charging Type C to Type C Cable for MacBook iPad" {
		t.Errorf("title: %q", o.Title)
	}
	if o.Number != "" {
		t.Errorf("the orders page shows no tracking number, got %q", o.Number)
	}
	if got[1].Status != StatusPending || got[1].Price == nil || *got[1].Price != 123450 || got[1].Title != "Camping Lantern Rechargeable LED 3 Modes" {
		t.Errorf("second order: %+v", got[1])
	}
	if got[2].Status != StatusDelivered || got[2].OrderedOn != "2026-10-30" {
		t.Errorf("third order: %+v", got[2])
	}
	if !got[3].Closed || got[3].Title != "Phone case for iPhone 15 Pro, clear" {
		t.Errorf("fourth order: %+v", got[3])
	}
}

const aliOrdersFR = `Mes commandes
En attente de livraison
Date de commande : 12 nov. 2026
N° de commande : 8187654321098765
Copier
Détails de la commande
Boutique Officielle Xiaomi
Écouteurs sans fil Bluetooth 5.3 avec réduction de bruit
12,34 €
x1
Total : 12,34 €
Suivre la commande
En attente d'expédition
Date de commande : 3 déc. 2026
N° de commande : 8188000011112222
Copier
Lampe de bureau LED pliable avec port USB
C$ 15.20
Total : C$ 15.20`

func TestReadAliExpressOrdersPageFR(t *testing.T) {
	got := ReadAliExpress(aliOrdersFR, "", nil)
	if len(got) != 2 {
		t.Fatalf("want 2 orders, got %d: %+v", len(got), got)
	}
	o := got[0]
	if o.Order != "8187654321098765" || o.Status != StatusInTransit || o.OrderedOn != "2026-11-12" {
		t.Errorf("first: %+v", o)
	}
	if o.Price == nil || *o.Price != 1234 || o.Currency != "EUR" {
		t.Errorf("price: %v %s", o.Price, o.Currency)
	}
	if o.Title != "Écouteurs sans fil Bluetooth 5.3 avec réduction de bruit" {
		t.Errorf("title: %q", o.Title)
	}
	b := got[1]
	if b.Status != StatusPending || b.OrderedOn != "2026-12-03" || b.Price == nil || *b.Price != 1520 || b.Currency != "CAD" {
		t.Errorf("second: %+v (price %v)", b, b.Price)
	}
}

func TestReadAliExpressTrackingPage(t *testing.T) {
	page := `Track your order
Delivery to Montreal
Estimated delivery: Dec 3 - Dec 10
AliExpress Standard Shipping
Tracking number: LP00712345678901
Copy
Nov 28, 2026 10:22 Departed from country of origin
Nov 26, 2026 08:01 Received by logistics company`
	got := ReadAliExpress(page, "https://www.aliexpress.com/p/tracking/index.html?_addShare=no&tradeOrderId=8187654321098765", nil)
	if len(got) != 1 {
		t.Fatalf("want 1, got %+v", got)
	}
	o := got[0]
	if o.Order != "8187654321098765" || o.Number != "LP00712345678901" || o.Carrier != "cainiao" || o.Status != StatusInTransit {
		t.Errorf("got %+v", o)
	}
}

func TestReadAliExpressCards(t *testing.T) {
	cards := []string{
		"Awaiting delivery\nOrder date: Nov 12, 2026\nOrder ID: 8187654321098765\nCopy\nBaseus Official Store\nUSB C Cable 100W\n€4.21\nx2\nTotal:€8.42\nTrack order\nhttps://www.aliexpress.com/p/order/detail.html?orderId=8187654321098765",
		// the same order again (the page lists it twice): merged, not doubled
		"Order ID: 8187654321098765\nTracking number: RR123456785CN",
		// no label, only the link
		"Completed\nPlaced on 2026-10-30\nSmart watch strap 22mm silicone\nUS $3.45\nhttps://www.aliexpress.com/p/order/detail.html?orderId=3036123456789012",
	}
	got := ReadAliExpress("", "", cards)
	if len(got) != 2 {
		t.Fatalf("want 2, got %+v", got)
	}
	if got[0].Number != "RR123456785CN" || got[0].Title != "USB C Cable 100W" {
		t.Errorf("merged: %+v", got[0])
	}
	if got[1].Order != "3036123456789012" || got[1].Status != StatusDelivered || got[1].OrderedOn != "2026-10-30" || got[1].Currency != "USD" || *got[1].Price != 345 {
		t.Errorf("link order: %+v", got[1])
	}
}

func TestParseLooseDate(t *testing.T) {
	for in, want := range map[string]string{
		"Nov 12, 2026": "2026-11-12", "12 nov. 2026": "2026-11-12", "12. November 2026": "2026-11-12", "2026-11-12": "2026-11-12",
		"12.11.2026": "2026-11-12", "3 de diciembre de 2026": "2026-12-03", "Feb 30, 2026": "", "nothing": "",
	} {
		if got := ParseLooseDate(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// The live page glues its pieces together: "Copy" right after the order
// number, the state right before the date. The bookmarklet's boxes can also
// miss the orders altogether; then the page's text is read instead.
func TestReadAliExpressGluedText(t *testing.T) {
	text := "AliExpress\nOrders\nCompletedOrder date: Mar 3, 2025Order ID: 8190123456789012Copy\nOrder details\nSome Store\nWireless earbuds with charging case\nCA$12.34\nx1\nTotal:CA$12.34\n" +
		"Awaiting deliveryOrder date: Mar 9, 2025Order ID: 3051234567890123Copy\nAnother Store\nLED strip lights 5m\nCA$7.80\n"
	got := ReadAliExpress(text, "https://www.aliexpress.com/p/order/index.html", []string{"Recommended for you", "Sale"})
	if len(got) != 2 {
		t.Fatalf("want 2, got %+v", got)
	}
	if got[0].Order != "8190123456789012" || got[0].Status != StatusDelivered || got[0].OrderedOn != "2025-03-03" || got[0].Currency != "CAD" || *got[0].Price != 1234 {
		t.Errorf("first: %+v", got[0])
	}
	if got[1].Order != "3051234567890123" || got[1].Status != StatusInTransit || got[1].OrderedOn != "2025-03-09" {
		t.Errorf("second: %+v", got[1])
	}
}

// A page in a language without a known "Order ID" label: cut at the numbers.
func TestReadAliExpressNoLabel(t *testing.T) {
	text := "Narudžbe\n12.03.2025\n8190123456789012 Kopiraj\nBežične slušalice\n€9.99\n15.03.2025\n8190123456789999 Kopiraj\nUSB kabel 2m\n€2.10\n"
	got := ReadAliExpress(text, "", nil)
	if len(got) != 2 || got[0].Order != "8190123456789012" || got[1].Order != "8190123456789999" {
		t.Fatalf("got %+v", got)
	}
	if got[1].Title != "USB kabel 2m" {
		t.Errorf("title: %+v", got[1])
	}
}

// The live orders page as of December 2026 (desktop, English): "Ref.
// Number" and "Date", no "Order ID" anywhere.
const aliOrdersLive2026 = `View all
To pay (0)
Processing (1)
Processed (1)
Completed
Deleted orders
Processing
Date: Dec 5, 2026
Ref. Number: 3078307379366097Copy
Details
Honghong Digital Technology Store
Smart Display Screen Wireless Charging Powerbank for Magsafe iPhone 1...
007 Silver, 5000mAh, China Mainland
US $17.97
x1
Total:US $28.42
Edit address
Awaiting delivery
Date: Nov 15, 2026
Ref. Number: 3077643681796097
Copy
Details
Choice | Shop1104699029 Store
Guitar Luthier Tools Kit String Action Ruler Understring Radius Gauge Gui...
A type 48 pcs kit
US $30.64
x1
Total:US $30.64
Confirm received
Track status
Completed
Date: Aug 14, 2026
Ref. Number: 3075898066656097
Copy
Details
`

func TestReadAliExpressLive2026(t *testing.T) {
	got := ReadAliExpress(aliOrdersLive2026, "https://www.aliexpress.com/p/order/index.html", nil)
	if len(got) != 3 {
		t.Fatalf("want 3, got %+v", got)
	}
	a, b, c := got[0], got[1], got[2]
	if a.Order != "3078307379366097" || a.Status != StatusPending || a.OrderedOn != "2026-12-05" || *a.Price != 2842 || a.Currency != "USD" ||
		a.Store != "Honghong Digital Technology Store" || a.Title != "Smart Display Screen Wireless Charging Powerbank for Magsafe iPhone 1..." {
		t.Errorf("processing: %+v", a)
	}
	if b.Order != "3077643681796097" || b.Status != StatusInTransit || b.OrderedOn != "2026-11-15" || *b.Price != 3064 || b.Store != "Shop1104699029 Store" || b.Title[:12] != "Guitar Luthi" {
		t.Errorf("awaiting delivery: %+v", b)
	}
	if c.Order != "3075898066656097" || c.Status != StatusDelivered || c.OrderedOn != "2026-08-14" {
		t.Errorf("completed: %+v", c)
	}
}

// The bookmarklet sends the orders page's boxes, then the tracking pages it
// read for the shipped ones (text and address): the order gets its number.
func TestReadAliExpressCardsWithTrackingPages(t *testing.T) {
	cards := []string{
		"Awaiting delivery\nDate: Nov 15, 2026\nRef. Number: 3077643681796097Copy\nDetails\nChoice | Shop1104699029 Store\nGuitar Luthier Tools Kit\nUS $30.64\nx1\nTotal:US $30.64\nhttps://www.aliexpress.com/p/order/detail.html?orderId=3077643681796097",
		"Completed\nDate: Aug 14, 2026\nRef. Number: 3075898066656097Copy\nDetails\nSome Store\nCable\nUS $2.00",
		// the tracking page, one line per piece of text
		"Track your order\nShipped\nAliExpress Selection Standard\nTracking number\nLP00712345678901\nCopy\nDec 1, 2026 10:22\nDeparted from country of origin\nhttps://www.aliexpress.com/p/tracking/index.html?_addShare=no&_login=yes&tradeOrderId=3077643681796097",
	}
	got := ReadAliExpress("", "https://www.aliexpress.com/p/order/index.html", cards)
	if len(got) != 2 {
		t.Fatalf("want 2, got %+v", got)
	}
	if got[0].Order != "3077643681796097" || got[0].Number != "LP00712345678901" || got[0].Title != "Guitar Luthier Tools Kit" || got[0].State != "Awaiting delivery" {
		t.Errorf("tracked: %+v", got[0])
	}
	if got[1].Status != StatusDelivered {
		t.Errorf("completed: %+v", got[1])
	}
}

func TestAliStatesFrench(t *testing.T) {
	for line, want := range map[string]string{"Commande terminée": StatusDelivered, "Complétée": StatusDelivered, "En attente de livraison": StatusInTransit, "En cours de traitement": StatusPending} {
		if st := aliStateOf(line); st == nil || st.status != want {
			t.Errorf("%q: got %+v", line, st)
		}
	}
}

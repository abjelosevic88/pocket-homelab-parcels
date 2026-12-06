package track

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The live orders page as of December 2026 (desktop, English), selected
// and copied: "Ref. Number" and "Date". The same page in French and with
// no labels at all must read the same: nothing depends on the words.
const aliOrdersEN = `View all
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

const aliOrdersFR = `Tout afficher
À payer (0)
Terminée
Date : 5 déc. 2026
N° de réf. : 3078307379366097Copier
Détails
Boutique Honghong Digital Technology
Écran d'affichage intelligent batterie externe de charge sans fil pour iPhone
17,97 $CA
x1
Total : 17,97 $CA
En attente de livraison
Date : 15 nov. 2026
N° de réf. : 3077643681796097
Copier
Kit d'outils de luthier pour guitare, règle d'action des cordes
30,64 $CA
`

func TestAliOrdersFromTextEN(t *testing.T) {
	got := AliOrdersFromText(aliOrdersEN, "https://www.aliexpress.com/p/order/index.html", nil)
	if len(got) != 3 {
		t.Fatalf("want 3, got %+v", got)
	}
	a, b, c := got[0], got[1], got[2]
	if a.Order != "3078307379366097" || a.OrderedOn != "2026-12-05" || a.Title != "Smart Display Screen Wireless Charging Powerbank for Magsafe iPhone 1..." {
		t.Errorf("first: %+v", a)
	}
	// two different prices in the block: which is the total would be a guess
	if a.Price != nil {
		t.Errorf("first price guessed: %v", *a.Price)
	}
	if b.Order != "3077643681796097" || b.OrderedOn != "2026-11-15" || b.Price == nil || *b.Price != 3064 || b.Currency != "USD" || b.Title[:12] != "Guitar Luthi" {
		t.Errorf("second: %+v", b)
	}
	if c.Order != "3075898066656097" || c.OrderedOn != "2026-08-14" || c.Number != "" {
		t.Errorf("third: %+v", c)
	}
}

// The same orders on a French page: the reader knows no French and needs none.
func TestAliOrdersFromTextFR(t *testing.T) {
	got := AliOrdersFromText(aliOrdersFR, "", nil)
	if len(got) != 2 {
		t.Fatalf("want 2, got %+v", got)
	}
	if got[0].Order != "3078307379366097" || got[0].OrderedOn != "2026-12-05" || got[0].Price == nil || *got[0].Price != 1797 || got[0].Currency != "CAD" {
		t.Errorf("first: %+v", got[0])
	}
	if got[0].Title != "Écran d'affichage intelligent batterie externe de charge sans fil pour iPhone" {
		t.Errorf("first title: %q", got[0].Title)
	}
	if got[1].Order != "3077643681796097" || got[1].Title[:14] != "Kit d'outils d" {
		t.Errorf("second: %+v", got[1])
	}
}

// A language Parcels has never seen, numbers glued to the next word.
func TestAliOrdersFromTextAnyLanguage(t *testing.T) {
	text := "Narudžbe\nIsporučeno12.03.2025\n8190123456789012Kopiraj\nBežične slušalice s kutijom za punjenje\n€9.99\nNa putu15.03.2025\n8190123456789999 Kopiraj\nUSB kabel dva metra brzo punjenje\n€2.10\n"
	got := AliOrdersFromText(text, "", nil)
	if len(got) != 2 || got[0].Order != "8190123456789012" || got[1].Order != "8190123456789999" {
		t.Fatalf("got %+v", got)
	}
	if got[0].Title != "Bežične slušalice s kutijom za punjenje" || got[1].Title != "USB kabel dva metra brzo punjenje" || *got[1].Price != 210 {
		t.Errorf("got %+v", got)
	}
}

// An order's tracking page, pasted: the link names the order, the number
// is known by its shape.
func TestAliOrdersFromTrackingPage(t *testing.T) {
	page := `Track your order
Delivery to Montreal
AliExpress Standard Shipping
Tracking number: LP00712345678901
Copy
Nov 28, 2026 10:22 Departed from country of origin`
	got := AliOrdersFromText(page, "https://www.aliexpress.com/p/tracking/index.html?_addShare=no&tradeOrderId=8187654321098765", nil)
	if len(got) != 1 || got[0].Order != "8187654321098765" || got[0].Number != "LP00712345678901" || got[0].Carrier != "cainiao" {
		t.Fatalf("got %+v", got)
	}
}

// Boxes cut by an old bookmarklet: the same order twice is one order, an
// order only its link names is found.
func TestAliOrdersFromCards(t *testing.T) {
	cards := []string{
		"Awaiting delivery\nDate: Nov 12, 2026\nRef. Number: 8187654321098765\nCopy\nUSB C Cable 100W fast charging\n€8.42\nhttps://www.aliexpress.com/p/order/detail.html?orderId=8187654321098765",
		"8187654321098765\nTracking number: RR123456785CN",
		"Completed\n2026-10-30\nSmart watch strap 22mm silicone\nUS $3.45\nhttps://www.aliexpress.com/p/order/detail.html?orderId=3036123456789012",
		"Recommended for you",
	}
	got := AliOrdersFromText("", "", cards)
	if len(got) != 2 {
		t.Fatalf("want 2, got %+v", got)
	}
	if got[0].Number != "RR123456785CN" || got[0].Title != "USB C Cable 100W fast charging" || *got[0].Price != 842 {
		t.Errorf("merged: %+v", got[0])
	}
	if got[1].Order != "3036123456789012" || got[1].OrderedOn != "2026-10-30" || got[1].Currency != "USD" || *got[1].Price != 345 {
		t.Errorf("link order: %+v", got[1])
	}
}

func TestAmount(t *testing.T) {
	for in, want := range map[string]int64{"US $30.64": 3064, "Total:US $28.42": 2842, "30,64 $CA": 3064, "€1,234.50": 123450, "1.234,50 €": 123450, "12 zł": 1200} {
		got, _ := Amount(in)
		if got == nil || *got != want {
			t.Errorf("%q: got %v, want %d", in, got, want)
		}
	}
	if got, _ := Amount("US $17.97 x1 Total:US $28.42"); got != nil {
		t.Errorf("two prices: got %d", *got)
	}
	if _, cur := Amount("30,64 $CA"); cur != "CAD" {
		t.Errorf("currency: %q", cur)
	}
}

func TestParseLooseDate(t *testing.T) {
	for in, want := range map[string]string{
		"Nov 12, 2026": "2026-11-12", "12 nov. 2026": "2026-11-12", "12. November 2026": "2026-11-12", "2026-11-12 10:22": "2026-11-12",
		"12.11.2026": "2026-11-12", "12 de noviembre de 2026": "2026-11-12", "3 мар. 2026": "2026-03-03", "30/02/2026": "", "soon": "",
		"Mar 3, 2025Order ID: 8190123456789012": "2025-03-03",
	} {
		if got := ParseLooseDate(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// Cainiao's answer for an Economy parcel months after the hand-over to the
// destination's post: the overall status stays "DELIVERING", which is not
// "out for delivery"; the latest step says where it is.
func TestCainiaoHandedOver(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"module":[{"mailNo":"UW930064755KG","status":"DELIVERING","statusDesc":"Delivering","mailType":"Economy",
			"detailList":[{"timeStr":"2026-09-04 13:23:29","timeZone":"GMT+8","actionCode":"LH_ARRIVE","standerdDesc":"Arrived at linehaul office"},
			{"timeStr":"2026-08-23 13:51:16","timeZone":"GMT+8","actionCode":"LH_DEPART","standerdDesc":"Departed from departure country/region"}]},
			{"mailNo":"LP00700000000002","status":"SIGN","detailList":[{"timeStr":"2026-09-04 13:23:29","timeZone":"GMT+8","actionCode":"LH_ARRIVE","standerdDesc":"Arrived at linehaul office"}]}]}`))
	}))
	defer srv.Close()
	c := &Cainiao{Base: srv.URL, HTTP: srv.Client()}
	got, err := c.Get(context.Background(), []string{"UW930064755KG", "LP00700000000002"})
	if err != nil {
		t.Fatal(err)
	}
	if r := got["UW930064755KG"]; r == nil || r.Status != StatusInTransit || r.Text != "Arrived at linehaul office" {
		t.Errorf("handed over = %+v", r)
	}
	// an end the overall status names still counts
	if r := got["LP00700000000002"]; r == nil || r.Status != StatusDelivered {
		t.Errorf("signed = %+v", r)
	}
}

func TestAliCodes(t *testing.T) {
	for codes, want := range map[string]string{"FINISH": "completed", "TRACKING,CONFIRM_GOODS,WAIT_BUYER_ACCEPT_GOODS": "", "IN_CANCEL": "cancelled", "": "",
		// the buttons' codes, as the orders page of December 2026 gives them
		"REPURCHASE,DELETE": "ended", "TRACKING,CONFIRM_GOODS": "", "MODIFY_ADDRESS,ORDER_STATUS_2": "", "DELETE,CONFIRM_GOODS": ""} {
		if got := AliOrderState(strings.Split(codes, ",")); got != want {
			t.Errorf("%s = %q, want %q", codes, got, want)
		}
	}
	if !AliPackageDelivered([]string{"SIGN"}) || AliPackageDelivered([]string{"WAIT_SIGN", "LH_ARRIVE"}) || AliPackageDelivered([]string{"SIGN_FAILED"}) {
		t.Error("package codes read wrong")
	}
}

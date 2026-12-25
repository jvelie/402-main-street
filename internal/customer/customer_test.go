package customer

import (
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jvelie/402-main-street/internal/bank"
)

// visitAll sends every customer at once. The bank keeps their troubles apart.
func visitAll(t *testing.T, m mistakes) map[string]Visit {
	t.Helper()
	b, err := bank.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	shop := openShop(t, b, m)

	visits := make([]Visit, len(All))
	var street sync.WaitGroup
	for i, c := range All {
		street.Go(func() { visits[i] = c.Send(t.Context(), shop, b) })
	}
	street.Wait()

	byID := map[string]Visit{}
	for _, v := range visits {
		byID[v.Customer] = v
	}
	return byID
}

// Every mistake has to upset the customers it hurts, and nobody else.
func TestCustomersNoticeMistakes(t *testing.T) {
	everyoneWhoPays := "price buy receipt broken wrong oldprice refused friends closed double dropped dropped-late restarted slow pending lost web"
	for name, c := range map[string]struct {
		mistakes mistakes
		unhappy  string
	}{
		"no mistakes": {mistakes{}, ""},
		// Version 1 has no order numbers, and its provider has no words for a pending or a used payment.
		"version 1":                         {mistakes{oldVersion: true}, "dropped-late restarted pending lost"},
		"no menu":                           {mistakes{noMenu: true}, "menu"},
		"wrong price":                       {mistakes{price: "20000"}, everyoneWhoPays},
		"wrong price for the poem":          {mistakes{dearPoem: true}, "receipt friends double dropped restarted"},
		"takes other coins, too":            {mistakes{coinsFirst: true}, ""},
		"only takes numbered orders":        {mistakes{wantsNumbers: true}, ""},
		"lets others keep the price":        {mistakes{publicPrice: true}, "price"},
		"no name for the coin":              {mistakes{noCoinName: true}, everyoneWhoPays},
		"believes the customer's price":     {mistakes{believes: true}, "oldprice"},
		"collects first":                    {mistakes{collectsFirst: true}, "broken wrong"},
		"collects even if the order failed": {mistakes{collectsBlind: true}, "broken wrong"},
		"ignores a failed payment":          {mistakes{ignoresNo: true}, "refused"},
		"forgets what it delivered":         {mistakes{forgets: true}, "friends dropped dropped-late restarted"},
		"starts again while it is busy":     {mistakes{startsAgain: true}, "friends dropped restarted"},
		"ignores the order number":          {mistakes{ignoresNumber: true}, "restarted"},
		"only looks at who paid":            {mistakes{onlyWallets: true}, "receipt"},
		"remembers that a payment failed":   {mistakes{remembersNo: true}, "refused"},
		// When the customer comes back, the sale is over, and the payment is public: the shop can't know who they are.
		"asks the customer to wait":         {mistakes{asksToWait: true}, "dropped"},
		"has no tickets":                    {mistakes{noTickets: true}, "dropped-late"},
		"needs a ticket or number":          {mistakes{needsTicket: true}, "dropped"},
		"insists on the first payment":      {mistakes{wantsTheFirst: true}, "restarted"},
		"gives the bank five seconds":       {mistakes{impatient: true, givesUp: true}, "slow lost"},
		"doesn't wait for a slow bank":      {mistakes{impatient: true, givesUp: true, noBankNoCry: true}, "slow"},
		"takes a pending payment for a no":  {mistakes{takesLateAsNo: true}, "pending lost"},
		"asks the bank twice, but forgets":  {mistakes{lateIsNews: true}, "lost"},
		"gives up when an answer gets lost": {mistakes{givesUp: true}, "lost"},
		"doesn't listen to a no with a 400": {mistakes{onlyHearsOK: true}, "lost"},
		"no receipt":                        {mistakes{noReceipt: true}, "receipt slow"},
		"a receipt for a failed payment":    {mistakes{falseReceipt: true}, "refused"},
		"lets others keep the goods":        {mistakes{isGenerous: true}, "receipt"},
		"doesn't talk to web pages":         {mistakes{noBrowsers: true}, "web"},
		"hides its own errors":              {mistakes{hidesErrors: true}, "broken wrong"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			expected := strings.Fields(c.unhappy)
			for id, v := range visitAll(t, c.mistakes) {
				if v.Happy == slices.Contains(expected, id) {
					t.Errorf("%s: happy=%t, %s", id, v.Happy, v.Problem)
					for _, line := range v.Talk {
						t.Log(line)
					}
				}
			}
		})
	}
}

// The inspector has to find what no customer notices.
func TestInspectorNoticesMistakes(t *testing.T) {
	for name, c := range map[string]struct {
		mistakes mistakes
		problem  string
	}{
		"no mistakes":                     {mistakes{}, ""},
		"only takes numbered orders":      {mistakes{wantsNumbers: true}, ""},
		"asks the customer to wait":       {mistakes{asksToWait: true}, ""},
		"insists on the first payment":    {mistakes{wantsTheFirst: true}, "but once got 409"},
		"only looks at the order number":  {mistakes{onlyLooksAtID: true}, "a joke with the order number of the poem"},
		"starts again while it is busy":   {mistakes{startsAgain: true}, "for one payment|paid, but got|for one order number"},
		"ignores the order number":        {mistakes{ignoresNumber: true}, "paid [23] times for one order number"},
		"remembers only the order number": {mistakes{onlyNumbers: true}, "for one payment|paid, but got"},
		"doesn't look at the spelling":    {mistakes{readsLoosely: true}, "capital letters"},
		"reads address and nonce as one":  {mistakes{readsAsOne: true}, "at the end of the address"},
		"trusts anybody with a payment":   {mistakes{trustsAnybody: true}, "sent it with an order number"},
		"never forgets a sale":            {mistakes{neverForgets: true}, "sent it with nothing else"},
		"has one ticket for everybody":    {mistakes{oneTicket: true}, "sent it with what was on the price notice"},
		"stumbles over nonsense":          {mistakes{stumbles: true}, "instead of a payment, and got 500"},
		"stumbles over odd extensions":    {mistakes{stumblesLater: true}, "extensions 7, and got 500"},
		"takes money for a HEAD request":  {mistakes{sellsHeads: true}, "HEAD"},
		"believes the customer's price":   {mistakes{believes: true}, "another wallet than the shop's"},
		"takes a used payment for a sale": {mistakes{usedIsPaid: true}, "a payment that was cancelled"},
		"sells while the bank is closed":  {mistakes{noBankNoCry: true}, "the bank was closed and nobody paid"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b, err := bank.Open()
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			v := Inspector.Send(t.Context(), openShop(t, b, c.mistakes), b)
			if v.Happy != (c.problem == "") || !regexp.MustCompile(c.problem).MatchString(v.Problem) {
				t.Errorf("happy=%t, %q, want %q", v.Happy, v.Problem, c.problem)
				for _, line := range v.Talk {
					t.Log(line)
				}
			}
		})
	}
}

// These mistakes spoil the shop for whoever else is there, so their customers have to come alone.
func TestMistakesThatUpsetEverybody(t *testing.T) {
	for id, c := range map[string]struct {
		mistakes mistakes
		problem  string
	}{
		"closed":  {mistakes{closesForGood: true}, "open again"},
		"receipt": {mistakes{mixesOrders: true}, "something else instead of the poem"},
	} {
		b, err := bank.Open()
		if err != nil {
			t.Fatal(err)
		}
		defer b.Close()
		customer, _ := Find(id)
		if v := customer.Send(t.Context(), openShop(t, b, c.mistakes), b); v.Happy || !strings.Contains(v.Problem, c.problem) {
			t.Errorf("%s: happy=%t, %q", id, v.Happy, v.Problem)
		}
	}
}

func TestBusyShop(t *testing.T) {
	soon := time.Now().Add(5 * time.Second).UTC().Format(http.TimeFormat)
	for _, c := range []struct {
		status int
		later  string
		wait   time.Duration // 0 if this isn't a shop that asks for a moment
	}{
		{409, "3", 3 * time.Second},
		{503, "0", time.Second},
		{202, "2", 2 * time.Second},
		{503, soon, 5 * time.Second},
		{409, "", 0},
		{402, "3", 0},
	} {
		wait, busy := answer{status: c.status, head: http.Header{"Retry-After": {c.later}}}.busy()
		if busy != (c.wait > 0) || busy && (wait > c.wait || wait < c.wait-2*time.Second) {
			t.Errorf("%d with Retry-After %q: busy=%t, wait=%s", c.status, c.later, busy, wait)
		}
	}
}

func TestNobodyIsThere(t *testing.T) {
	b, err := bank.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	buy, _ := Find("buy")
	if v := buy.Send(t.Context(), Shop{URL: "http://127.0.0.1:1", PayTo: payTo}, b); v.Happy || v.Problem == "" {
		t.Errorf("%+v", v)
	}
}

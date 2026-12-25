package customer

import (
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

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
	everyoneWhoPays := "buy receipt broken wrong closed double dropped dropped-late restarted slow pending lost web"
	for name, c := range map[string]struct {
		mistakes mistakes
		unhappy  string
	}{
		"no mistakes": {mistakes{}, ""},
		// Version 1 has no order numbers, and its provider has no words for a pending or a used payment.
		"version 1":                         {mistakes{oldVersion: true}, "dropped-late restarted pending lost"},
		"wrong price":                       {mistakes{price: "20000"}, "price"},
		"a price nobody can pay":            {mistakes{price: "1000001"}, everyoneWhoPays + " friends price refused"},
		"no name for the coin":              {mistakes{noCoinName: true}, everyoneWhoPays + " price"},
		"believes the customer's price":     {mistakes{believes: true}, "oldprice"},
		"collects first":                    {mistakes{collectsFirst: true}, "broken wrong"},
		"collects even if the order failed": {mistakes{collectsBlind: true}, "broken wrong"},
		"ignores a failed payment":          {mistakes{ignoresNo: true}, "refused"},
		"forgets what it delivered":         {mistakes{forgets: true}, "friends dropped dropped-late restarted"},
		"starts again while it is busy":     {mistakes{startsAgain: true}, "friends dropped restarted"},
		"ignores the order number":          {mistakes{ignoresNumber: true}, "restarted"},
		// When the customer comes back, the sale is over, and the payment is public: the shop can't know who they are.
		"asks the customer to wait":         {mistakes{asksToWait: true}, "dropped"},
		"needs an order number":             {mistakes{needsNumber: true}, "dropped"},
		"gives the bank five seconds":       {mistakes{impatient: true, givesUp: true}, "slow lost"},
		"takes a pending payment for a no":  {mistakes{takesLateAsNo: true}, "pending"},
		"gives up when an answer gets lost": {mistakes{givesUp: true}, "lost"},
		"no receipt":                        {mistakes{noReceipt: true}, "receipt"},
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
		"asks the customer to wait":       {mistakes{asksToWait: true}, ""},
		"starts again while it is busy":   {mistakes{startsAgain: true}, "a joke and a poem for one payment|paid, but got"},
		"ignores the order number":        {mistakes{ignoresNumber: true}, "paid 2 times for one order number"},
		"remembers only the order number": {mistakes{onlyNumbers: true}, "capital letters"},
		"doesn't look at the spelling":    {mistakes{readsLoosely: true}, "capital letters"},
		"trusts anybody with a payment":   {mistakes{trustsAnybody: true}, "and another order number"},
		"never forgets a sale":            {mistakes{neverForgets: true}, "no order number"},
		"stumbles over nonsense":          {mistakes{stumbles: true}, "500"},
		"takes money for a HEAD request":  {mistakes{sellsHeads: true}, "HEAD"},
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

// This mistake spoils the shop for whoever comes next, so its customer has to come alone.
func TestShopThatNeverReopens(t *testing.T) {
	b, err := bank.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	closed, _ := Find("closed")
	v := closed.Send(t.Context(), openShop(t, b, mistakes{closesForGood: true}), b)
	if v.Happy || !strings.Contains(v.Problem, "open again") {
		t.Errorf("happy=%t, %q", v.Happy, v.Problem)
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

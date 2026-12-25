package main

import (
	"errors"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/labstack/echo/v4"
	x402 "github.com/x402-foundation/x402/go/v2"
	x402http "github.com/x402-foundation/x402/go/v2/http"
	x402echo "github.com/x402-foundation/x402/go/v2/http/echo"
	evm "github.com/x402-foundation/x402/go/v2/mechanisms/evm/exact/server"
)

var menu = map[string]func() (string, error){
	"joke": func() (string, error) {
		return "Why don't jokes take credit cards? The fee is bigger than the punchline.", nil
	},
	"poem": func() (string, error) {
		time.Sleep(1500 * time.Millisecond) // a good poem takes a moment
		return "Roses are red, a cent is small. No account, no card, no form at all.", nil
	},
	"song": func() (string, error) {
		return "", errors.New("the song machine is broken")
	},
}

func main() {
	network := x402.Network(os.Getenv("NETWORK"))
	pay := x402echo.X402Payment(x402echo.Config{
		Routes: x402http.RoutesConfig{
			"GET /buy": {Accepts: x402http.PaymentOptions{
				{Scheme: "exact", Price: "$0.01", Network: network, PayTo: os.Getenv("PAY_TO")},
			}},
		},
		Facilitator: x402http.NewHTTPFacilitatorClient(&x402http.FacilitatorConfig{URL: os.Getenv("FACILITATOR_URL")}),
		Schemes:     []x402echo.SchemeConfig{{Network: network, Server: evm.NewExactEvmScheme()}},
	})

	shop := echo.New()
	shop.GET("/menu", func(c echo.Context) error {
		return c.JSON(http.StatusOK, []string{"joke", "poem", "song"})
	})
	shop.GET("/buy", func(c echo.Context) error {
		item := c.QueryParam("item")
		prepare, ok := menu[item]
		if !ok {
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "not on the menu"})
		}
		text, err := prepare()
		if err != nil {
			return err // Echo answers 500
		}
		return c.JSON(http.StatusOK, map[string]string{"item": item, "text": text})
	}, pay)
	log.Fatal(shop.Start("127.0.0.1:" + os.Getenv("PORT")))
}

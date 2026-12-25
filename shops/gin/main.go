package main

import (
	"errors"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	x402 "github.com/x402-foundation/x402/go/v2"
	x402http "github.com/x402-foundation/x402/go/v2/http"
	x402gin "github.com/x402-foundation/x402/go/v2/http/gin"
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
	pay := x402gin.X402Payment(x402gin.Config{
		Routes: x402http.RoutesConfig{
			"GET /buy": {Accepts: x402http.PaymentOptions{
				{Scheme: "exact", Price: "$0.01", Network: network, PayTo: os.Getenv("PAY_TO")},
			}},
		},
		Facilitator: x402http.NewHTTPFacilitatorClient(&x402http.FacilitatorConfig{URL: os.Getenv("FACILITATOR_URL")}),
		Schemes:     []x402gin.SchemeConfig{{Network: network, Server: evm.NewExactEvmScheme()}},
	})

	shop := gin.Default()
	shop.GET("/menu", func(c *gin.Context) {
		c.JSON(http.StatusOK, []string{"joke", "poem", "song"})
	})
	shop.GET("/buy", pay, func(c *gin.Context) {
		item := c.Query("item")
		prepare, ok := menu[item]
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "not on the menu"})
			return
		}
		text, err := prepare()
		if err != nil {
			_ = c.Error(err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "something broke"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"item": item, "text": text})
	})
	log.Fatal(shop.Run("127.0.0.1:" + os.Getenv("PORT")))
}

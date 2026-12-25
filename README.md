# 402 Main Street

The same one-cent shop, in every web framework.

With [x402](https://www.x402.org), a web shop can charge a single cent, without accounts or cards. The shops on this street all sell the same three things, each in a different framework. Find yours, copy the code, and build your own shop from there.

[![One house for every shop, and one window for every customer. It is lit if they left happy.](https://jvelie.github.io/402-main-street/street.svg)](https://jvelie.github.io/402-main-street/)

**[Walk down the street](https://jvelie.github.io/402-main-street/)**

## Why there are 18 customers

An example from the docs shows a good day: somebody pays and gets a joke. We also send in people with bad luck. Their connection breaks right after they paid. They click twice. The bank takes the money, but its answer gets lost.

They are all honest, and they all want the same: get what they paid for, and pay once.

We built nine shops exactly as the official quickstarts show, and 12 to 15 of the 18 customers left happy ([the numbers](docs/design.md#the-problem)). A shop on this street is finished when all 18 do. Then an inspector comes and tries to cheat: two things for one payment, or one for none.

That doesn't cover every bad day. [What the shops and the customers can't do](docs/design.md#what-it-cant-do) is written down, too.

## See it yourself

You need [Go](https://go.dev/dl/), and Node.js for this shop:

```
git clone https://github.com/jvelie/402-main-street
cd 402-main-street
go run . visit express
```

You don't need a wallet, an account or a cent. The shops, their x402 packages and the bank's checks are the real thing. Only the money is pretend.

To hear every word that one customer and the shop say to each other:

```
go run . visit express dropped-late
```

## Open a shop

Is your framework missing? `go run . list` shows the empty lots. One command puts a copy of the closest shop there, and you make it yours. When the customers leave happy, it opens with your name on it. [Here is how](CONTRIBUTING.md#open-a-shop).

There are smaller jobs, too. Some shops still have [a few unhappy customers](CONTRIBUTING.md#make-one-more-customer-happy). And if a payment ever went wrong for you, [tell us about it](CONTRIBUTING.md#tell-us-about-a-customer). You don't need to write code for that.

## What is where

| Folder | |
|---|---|
| `shops` | The shops. Each one is a folder that doesn't need anything else from here. |
| `internal/bank` | The pretend bank, which x402 calls a facilitator. It is the official x402 code on top of a pretend blockchain, so it can be slow or closed, or lose an answer, when we want it to. |
| `internal/customer` | The customers and their bad luck |
| `internal/shop` | Opens and closes the shops |
| `page` | The web page |

[Why it is built this way](docs/design.md)

Copy any shop you like, you don't have to mention us ([MIT No Attribution](shops/LICENSE)). Everything else is under the [MIT license](LICENSE).

Most of the street was built with an AI coding agent, Claude Code. The customers check its shops like everybody else's. 402 Main Street isn't run by the x402 project.

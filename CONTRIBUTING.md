# Come and help

You don't have to know x402. The open shops show how it works, and the customers tell you what they are missing.

There are four ways to help, from big to small:

- [Open a shop](#open-a-shop) in the framework you know
- [Make one more customer happy](#make-one-more-customer-happy) in a shop that is already open
- [Tell us about a customer](#tell-us-about-a-customer) who had bad luck. No code needed.
- [Keep a shop](#keep-a-shop)

## Open a shop

You need git, whatever your framework needs, and [Go](https://go.dev/dl/) for the customers. If you don't want to install Go, unpack the [finished program](https://github.com/jvelie/402-main-street/releases/latest) in the folder `402-main-street`, and use `./mainstreet` in place of `go run .`.

```
git clone https://github.com/jvelie/402-main-street
cd 402-main-street
go run . open rails your-github-name
go run . visit rails
```

1. **Pick a lot.** `go run . list` shows the empty ones. If your framework isn't there, say which open shop is closest to it: `go run . open my-framework your-github-name express`. If there is an [issue](https://github.com/jvelie/402-main-street/issues) for your lot, write there that you're building, so that nobody else builds the same shop.
2. **Make the shop yours.** It starts as a copy of the closest shop that is open, and needs the same tools until you have changed that. Rewrite it the way people who know your framework would write it, and change its [sign](#the-sign), too. Everything stays in one folder, such as `shops/rails`.
3. **Let the customers in**, as often as you like. If one of them is unhappy, listen to every word: `go run . visit rails lost`. What your shop printed is in `shops/rails/shop.log`. When all of them are happy, an inspector comes and tries to cheat: two things for one payment, or one for none.
4. **Send a pull request.** A machine that only has what your sign names sends the same customers into your shop. If you're new to GitHub, the machine waits until one of us lets it start. To try the same at home, clone your branch into an empty folder, and visit the shop there. If everything is as your sign says, somebody reads it, and your shop opens with your name on it.

### What every shop sells

| Request | Answer |
|---|---|
| `GET /menu` | Free: `["joke","poem","song"]` |
| `GET /buy?item=joke` without a payment | `402` and a price notice: one cent for `PAY_TO` on `NETWORK`, and nobody has to sign a payment that is good for more than an hour |
| `GET /buy?item=joke` | One cent: `{"item":"joke","text":"Why don't jokes take credit cards? The fee is bigger than the punchline."}` |
| `GET /buy?item=poem` | One cent: `{"item":"poem","text":"Roses are red, a cent is small. No account, no card, no form at all."}`, after a second and a half, because a good poem takes a moment |
| `GET /buy?item=song` | The song machine is broken. The shop's own code fails with an error, and nobody pays. |
| `GET /buy?item=soup` | `400` with `{"error":"not on the menu"}`, and nobody pays |
| `HEAD /buy?item=joke` | Nobody pays, because the answer to a `HEAD` request never has any goods in it. Many frameworks treat it like `GET`. |

The shop reads four environment variables: `PORT`, `PAY_TO` (the shop's wallet), `NETWORK` and `FACILITATOR_URL` (the bank). It listens on `127.0.0.1`.

### Things that are good to know

- **There is no x402 package for your framework?** That's why your shop is needed. The official packages have a part that works without any framework: [`x402HTTPResourceServer`](https://github.com/x402-foundation/x402/blob/main/typescript/packages/core/README.md#framework-integration) in JavaScript, and `x402HTTPResourceServerSync` in Python. Ask `processHTTPRequest` first, then make the goods, and then let `processSettlement` collect the money. If that fails, send its answer instead of the goods. The source of `@x402/express` shows every step. Or take the payments by hand, like the Bun shop. x402 needs three headers and two questions to the bank.
- **The same order comes again?** That's what most of the bad luck comes down to. Let the customer wait for the first answer, and give them the same one. [Here is the rule](docs/design.md#decisions). If your framework works with threads, look at the Sinatra shop.
- **A payment is written in an unusual way?** The complete shops don't take those, because [one payment could look like two](docs/design.md#decisions). If you use an x402 package, take the header off the request as well. Otherwise the package reads it again, and it may be less strict than you.
- **Your framework can't let them wait?** Answer `409` or `503` with a `Retry-After` header, and the customers come back a moment later. But a simple program, which sends back neither the ticket nor an order number, only gets its goods while the shop still works on them. So waiting is better.
- **Is there a cache on the way?** It must not keep the goods or the price notice for somebody else. Leave `public` out of `Cache-Control`.

### The sign

`shop.json` tells the customers how to find and open the shop:

| Field | What it says |
|---|---|
| `name`, `language` | What is written on the house |
| `made` | `official` if the shop uses a package from the x402 project, `community` for a package from somebody else, `by hand` if it uses none |
| `x402` | The name of that package. Leave it empty for a shop made by hand. |
| `keeper` | Your GitHub name |
| `code` | The file that people should read first |
| `image` | A Docker image that has everything the shop needs. You don't need Docker yourself, only the machine that checks your pull request does. |
| `install`, `start` | The commands that get the packages and open the shop, one for each. If your shop has to be compiled first, let a script do both, such as `npm start`. `{port}` stands for the port. |
| `env` | More environment variables, if the shop needs any |
| `unhappy` | The customers who don't leave happy yet, and why |

A shop can open with a few unhappy customers, as long as its sign is honest about them and everybody has [an ordinary day](https://jvelie.github.io/402-main-street/#customers). It's fine to leave the bad luck to somebody else. But a shop that can be cheated can't open: if the inspector isn't happy, something is still wrong.

### What a good shop looks like

- Somebody who knows the framework could copy it into a real project today.
- It's short. One file, if the framework allows it.
- It has the same parts in the same order as the other shops, so that people can compare them. But it reads like your framework, not like a translation.
- Comments only say what the code can't.
- Packages have exact versions, and there are no lock files. Nobody can read those in a pull request.

You can use AI. Let the customers in before you send the shop, and be ready to explain every line. Please don't have more than two shops waiting for us at the same time.

## Make one more customer happy

Some shops are open but have unhappy customers. Look for `unhappy` in their `shop.json`: it says what is wrong, and where to find a shop that already has the answer. Fix it, take the customer off the list, and visit the shop again.

That's a good first pull request. The [good first issues](https://github.com/jvelie/402-main-street/contribute) show which ones are still free.

## Tell us about a customer

Did a payment go wrong for you, or for somebody you know? [Tell us what happened](https://github.com/jvelie/402-main-street/issues/new?template=customer.yml). If it can happen in a real shop, we send that customer into all of them.

If you want to write the customer yourself, they live in `internal/customer/customers.go`. Please open an issue first, because a new customer visits every shop on the street.

## Keep a shop

The keeper of a shop gets asked when it breaks, for example because a package has changed. If you use a framework every day and its keeper is gone, put your name on the sign. If you don't have time for your shop any more, say so. That's fine.

## The small print

Shops are under [MIT No Attribution](shops/LICENSE): people can copy them without naming anybody. Everything else is under [MIT](LICENSE). By sending a pull request you agree to that.

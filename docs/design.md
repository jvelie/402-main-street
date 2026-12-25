# Why it is built this way

## The problem

With x402, any web server can ask a cent for an answer. The x402 project has packages for a handful of frameworks. Everybody else has to write that part, or choose a package from the community.

The examples in the docs show a good day. But a payment has two sides that can lose sight of each other: the money can be gone while the goods are not there yet. The rules for that moment exist. They are spread over the [protocol](https://github.com/x402-foundation/x402/blob/main/specs/x402-specification-v2.md), the [payment scheme](https://github.com/x402-foundation/x402/blob/main/specs/schemes/exact/scheme_exact.md), an [extension](https://github.com/x402-foundation/x402/blob/main/specs/extensions/payment_identifier.md) and the [guides](https://docs.x402.org/guides/testing-your-x402-resource), and it's easy to ship a shop without having read them.

To see how much that matters, we built nine shops exactly as the official quickstarts show, and sent the customers in:

| Quickstart | Happy | Unhappy |
|---|---|---|
| Express, Fastify, Hono, Next.js | 13 of 18 | `dropped`, `dropped-late`, `restarted`, `lost`, `web` |
| FastAPI, Flask | 12 of 18 | the same, and `pending` |
| net/http, Gin, Echo | 15 of 18 | `dropped-late`, `lost`, `web` |

Most of them pay and then get nothing, or pay twice, because a connection broke. `web` shops from a web page, where the browser hides the menu and the price. This isn't the packages' fault. A quickstart has to be short, and remembering an order is the shop's job. But then somebody has to show what a whole shop looks like. Only `pending` shows a gap in a package: if the bank says "still on its way" with an error status, the one for Python doesn't ask again. Somebody [is already working on that](https://github.com/x402-foundation/x402/pull/4689).

(Visited on 24 December 2026, with version 2.35.0 of the JavaScript and Go packages and 2.32.0 of the Python package. To repeat it, visit the Fastify, Flask, Gin and Echo shops: until somebody finishes them, they are still like the quickstart.)

## What it should do

1. Somebody who knows a framework can copy a shop into a real project today.
2. Somebody who has never heard of x402 can add a shop in an evening.
3. Nobody needs money, an account or a key.
4. The page only claims what a machine has checked.

## Decisions

**Customers instead of test cases.** Every check is a person with a story: what happens to them, and what they want. If a check fails, the shop's keeper reads what went wrong from the customer's side, word for word. And somebody who has never written a line of code can suggest the next customer.

**A pretend blockchain, and nothing else that is pretend.** The bank is the facilitator from the official Go package. It checks real signatures. Only the blockchain below it lives in memory. On a test network, everybody would need a wallet with test coins, results would depend on strangers' servers, and nobody could say: now lose this answer.

**Bad luck happens at a moment, not at a time.** "The connection breaks when the money has moved" waits until the money has moved. If it waited for 300 milliseconds, the result would depend on how busy the computer is.

**One order, one payment, one answer.** This is the rule that all complete shops follow. An order is known by its number or, if the customer didn't send one, by the complete payment. If the same order comes again, the customer gets the same answer, even with a new payment, because [x402's guide for buyers](https://docs.x402.org/extensions/payment-identifier) tells them to try again like that. The shop doesn't collect the second payment. If anything else comes with a payment or a number that is already in use, the shop says so (`409`) and takes nothing.

**A pickup ticket.** Once a payment is collected, everybody can read it on the blockchain, and a stranger could ask for the goods with it. Only something that isn't on the blockchain tells the customer from the stranger. An order number does, but most programs don't send one. So the shops put a ticket on every price notice, a new one each time. x402 asks customers to send back what they find in `extensions`, and the official clients do, so the ticket comes back without anybody having to know about it. A sale with a ticket or a number is remembered for ten minutes. Without one, whoever is already waiting still gets the answer, and then the shop forgets the sale. The ticket is our own idea and not a part of x402. If you number your orders, make the numbers hard to guess: whoever knows one can pick up the goods.

**The shop and the bank have to see the same payment.** A shop recognises a payment by who signed it and by a number that is used only once (`from` and `nonce`). But some banks are generous about how these are written. With a space in the middle, without the first zero, or with a second `Nonce` behind the first, it's still the same payment to them. A shop that doesn't know this sees two payments. If the bank's answers get lost, it asks twice about both of them, takes "used up" for a yes both times, and hands out two jokes for one cent. Our own shops did that until we tried it. Now they only take payments in the usual form. And a shop made by hand doesn't pass a payment on as it came: the bank only gets the parts that the shop has read itself.

**An inspector comes last.** The customers are honest, but a shop that people copy also has to stand up to somebody who isn't. So when all customers are happy, the inspector tries to get two things for one payment, or one for none. They order ten times at once, come back as a stranger who found the payment on the blockchain, write it in eleven unusual ways, pay into another wallet, cancel the payment at the last moment, or order just before the bank closes. They come last so that somebody who builds a shop has one problem at a time.

**Ask the bank twice.** If the bank's answer about collecting the money gets lost, or the money is still on its way, the shop asks again. If the bank then says that the payment is already used up, that's a yes: the customer's signature names the shop, so the money can't have gone anywhere else. There is [one exception](#what-it-cant-do). And this only counts for the second answer. If the first one already says "used up", it is a no. The official packages also ask again when the money is still on its way, but then they take "used up" for a no. A bank with several servers can answer that, if one of them doesn't know which payments the others have sent off.

**The bank has two ways to say no.** In x402's own example, a no comes with status 200, and [from Coinbase](https://docs.cdp.coinbase.com/api-reference/v2/rest-api/x402-facilitator/settle-payment) with status 400. A shop has to understand both, above all when it asks twice. So for some customers, our bank answers like Coinbase's.

**Signs are honest.** A shop can open although some customers are unhappy, but its sign has to name them. The visit fails when the sign promises too much, and also when it promises too little. So a half-finished shop is welcome, everybody can see what is left to do, and nothing gets worse without somebody noticing.

**A shop is a folder.** Shops share no code, not even within one language. That means some lines exist sixteen times. But people copy a shop by copying a folder, and a pull request for one shop can't break another.

**No lock files.** The customers get the same packages as somebody who copies the shop today. If a new version of something breaks a shop, we want to know, and that's why the customers come back every Monday.

**A machine decides, and a person reads.** For a pull request, GitHub starts a fresh machine for every changed shop. It has no keys to anything, and the shop runs in a container on it, so all it can use is what its sign names. The verdict is there after a few minutes, not after a debate.

## What it can't do

- A shop with 18 happy customers and a happy inspector can still have a problem that nobody has run into. The number is a start and not a certificate.
- Some mistakes we know about get past the customers. They come back within seconds, so they don't notice a shop that forgets a sale after five. The bank never takes longer than six seconds, so they don't notice one that gives up after eight. They don't ask for a second receipt when they come back, because a shop built like x402's own example doesn't give one. And they can't try what only goes wrong when two answers cross within a few milliseconds.
- The shops take USDC on Ethereum-like networks, with the payment scheme `exact`. x402 can do more.
- A shop keeps its memory in one process, and a restart wipes it. Some hosts start several processes without asking (`WEB_CONCURRENCY`). A shop with more than one, or with goods that matter, needs a database for its memory.
- A program that sends back neither the ticket nor an order number is only safe while the shop is working on its order. If the connection breaks after the sale, it gets nothing when it comes back: the shop can't tell it from a stranger who found the payment on the blockchain. And a stranger who is quicker than the shop's answer can still get the same goods.
- A program that starts all over, with a new payment and without an order number, pays twice. To the shop, that's a new customer.
- A customer can also cancel a signed payment on the blockchain. The bank calls that "used up", too. If it happens in the very second when the bank's answer gets lost, the shop gives away a joke. If you sell something expensive, look on the blockchain whether the money has arrived.
- If the line to the bank breaks twice in a row, or the money is still on its way after the second question, the shop gives up, and the customer may have paid for nothing. A shop that sells more than jokes should write such payments down and look for them on the blockchain later.
- The pretend blockchain confirms everything the moment it is told to. Real ones have more kinds of bad days.

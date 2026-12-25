import asyncio
import os
import re
import uuid

import uvicorn
from fastapi import FastAPI, Request, Response
from fastapi.middleware.cors import CORSMiddleware
from fastapi.responses import JSONResponse
from starlette.datastructures import MutableHeaders
from x402.extensions.payment_identifier import (
    PAYMENT_IDENTIFIER,
    declare_payment_identifier_extension,
    extract_payment_identifier,
)
from x402.http import FacilitatorConfig, HTTPFacilitatorClient, PaymentOption, decode_payment_signature_header
from x402.http.middleware.fastapi import PaymentMiddlewareASGI
from x402.http.types import RouteConfig
from x402.mechanisms.evm.exact import ExactEvmServerScheme
from x402.schemas import SettleError, SettleResponse
from x402.server import x402ResourceServer

NETWORK, PAY_TO = os.environ["NETWORK"], os.environ["PAY_TO"]


async def joke():
    return "Why don't jokes take credit cards? The fee is bigger than the punchline."


async def poem():
    await asyncio.sleep(1.5)  # a good poem takes a moment
    return "Roses are red, a cent is small. No account, no card, no form at all."


async def song():
    raise RuntimeError("the song machine is broken")


menu = {"joke": joke, "poem": poem, "song": song}


# The bank checks and collects the payments. If its answer gets lost, ask again: the payment was good a
# moment ago and nobody else is using it, so if it is used up now, the lost answer was a yes. (Only the
# customer could have cancelled it in that second. If you sell something expensive, look for the money
# on the blockchain.)
class Bank(HTTPFacilitatorClient):
    async def settle(self, payment, price):
        try:
            return await super().settle(payment, price)
        except SettleError as error:
            # If the money is still on its way, the x402 package asks again itself, but not if the bank says so with
            # status 400, as Coinbase's does. Anything else is a no.
            if error.error_reason != "settlement_pending":
                raise
        except Exception:
            pass  # the answer got lost
        try:
            receipt = await super().settle(payment, price)
        except SettleError as error:
            receipt = error
        if receipt.error_reason == "invalid_exact_evm_nonce_already_used":
            return SettleResponse(success=True, transaction="", network=price.network, payer=receipt.payer)
        if isinstance(receipt, SettleError):
            raise receipt
        return receipt


# Every price notice has a new ticket on it. The customer's program sends it back together with the payment.
class PickupTicket:
    key = "pickup-ticket"
    dynamic_info_fields = ["ticket"]

    def enrich_declaration(self, declaration, request):
        return {"info": {"ticket": str(uuid.uuid4())}, "schema": {"type": "object"}}


bank = Bank(FacilitatorConfig(url=os.environ["FACILITATOR_URL"]))
till = x402ResourceServer(bank).register(NETWORK, ExactEvmServerScheme()).register_extension(PickupTicket())
price = RouteConfig(
    accepts=[PaymentOption(scheme="exact", price="$0.01", network=NETWORK, pay_to=PAY_TO)],
    extensions={
        "pickup-ticket": {},
        PAYMENT_IDENTIFIER: declare_payment_identifier_extension(),  # lets customers number their orders
    },
)

app = FastAPI()
app.add_middleware(PaymentMiddlewareASGI, routes={"GET /buy": price}, server=till)
orders = {}


# One order, one payment, one answer. If the connection breaks, the customer comes back with the same payment,
# or starts all over with a new payment for the same order number. Either way, they get what they paid for,
# and don't pay twice.
# The payment becomes public on the blockchain. Only a ticket or an order number tells its customer from a
# stranger, so without one, the shop forgets the order after the sale.
# This memory is for one process. If you have more, keep it in a database they share.
@app.middleware("http")
async def remember(request: Request, call_next):
    payment = request.headers.get("PAYMENT-SIGNATURE")
    try:
        key, order_id, secret = read(payment)
    except Exception:
        # No payment yet, or an unusual one. Hide it from the x402 package, which might accept it.
        del MutableHeaders(scope=request.scope)["PAYMENT-SIGNATURE"]
        return await call_next(request)

    async def serve():
        response = await call_next(request)
        return response.status_code, response.raw_headers, b"".join([part async for part in response.body_iterator])

    asked = (order_id, str(request.url))
    first = orders.get(key) or orders.get(order_id)
    if first and first[0] != asked:
        return JSONResponse({"error": "this payment or order number is already in use"}, 409)
    if not first:
        first = (asked, asyncio.create_task(serve()))
        orders[key] = orders[order_id] = first
        first[1].add_done_callback(lambda answer: tidy_up(key, order_id, secret, answer))
    status, headers, body = await asyncio.shield(first[1])
    response = Response(body, status)
    response.raw_headers = headers
    return response


def tidy_up(key, order_id, secret, answer):
    def forget():
        orders.pop(key)
        orders.pop(order_id, None)

    status, headers, _ = (500, [], b"") if answer.cancelled() or answer.exception() else answer.result()
    if status == 200 and b"payment-response" in dict(headers) and secret:
        asyncio.get_running_loop().call_later(10 * 60, forget)
    else:
        forget()


def read(payment):
    signed = decode_payment_signature_header(payment)
    paid = signed.payload["authorization"]
    wallet = paid["from"].lower()
    key = wallet + " " + paid["nonce"].lower()  # this exists only once
    # A bank could read an unusual payment in another way than we do, and then one payment would look like two.
    names = [name.lower() for name in [*signed.payload, *paid]]
    twice = len(names) > len(set(names))  # such as "nonce" and "Nonce"
    if twice or "permit2Authorization" in signed.payload or not re.fullmatch("0x[0-9a-f]{40} 0x[0-9a-f]{64}", key):
        raise ValueError("unusual payment")
    # An order is known by its number. If it has none, by the complete payment.
    number = extract_payment_identifier(signed)
    ticket = ((signed.extensions or {}).get("pickup-ticket") or {}).get("info", {}).get("ticket")
    return key, wallet + number if number else payment, number or ticket


app.add_middleware(  # lets web pages shop here
    CORSMiddleware, allow_origins=["*"], allow_headers=["*"], expose_headers=["PAYMENT-REQUIRED", "PAYMENT-RESPONSE"]
)


@app.get("/menu")
async def read_menu():
    return list(menu)


@app.get("/buy")
async def buy(item: str = ""):
    if item not in menu:
        return JSONResponse({"error": "not on the menu"}, 400)
    return {"item": item, "text": await menu[item]()}


if __name__ == "__main__":
    uvicorn.run(app, host="127.0.0.1", port=int(os.environ["PORT"]))

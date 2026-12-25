import asyncio
import os
import re

import uvicorn
from fastapi import FastAPI, HTTPException, Request, Response
from fastapi.middleware.cors import CORSMiddleware
from fastapi.responses import JSONResponse
from starlette.datastructures import MutableHeaders
from x402.extensions.payment_identifier import PAYMENT_IDENTIFIER, declare_payment_identifier_extension, extract_payment_identifier
from x402.http import FacilitatorConfig, HTTPFacilitatorClient, PaymentOption, decode_payment_signature_header
from x402.http.middleware.fastapi import PaymentMiddlewareASGI
from x402.http.types import RouteConfig
from x402.mechanisms.evm.exact import ExactEvmServerScheme
from x402.schemas import SettleError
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
    async def settle(self, *payment):
        try:
            return await super().settle(*payment)
        except SettleError:
            raise  # the bank did answer, and it was a no
        except Exception:
            receipt = await super().settle(*payment)
            if receipt.error_reason == "invalid_exact_evm_nonce_already_used":
                receipt.success, receipt.error_reason = True, None
            return receipt


bank = Bank(FacilitatorConfig(url=os.environ["FACILITATOR_URL"]))
till = x402ResourceServer(bank).register(NETWORK, ExactEvmServerScheme())
price = RouteConfig(
    accepts=[PaymentOption(scheme="exact", price="$0.01", network=NETWORK, pay_to=PAY_TO)],
    extensions={PAYMENT_IDENTIFIER: declare_payment_identifier_extension()},  # lets customers number their orders
)

app = FastAPI()
app.add_middleware(PaymentMiddlewareASGI, routes={"GET /buy": price}, server=till)
orders = {}


# One order, one payment, one answer. If the connection breaks, the customer comes back with the same
# payment and gets what they paid for. If they start over with a new payment for the same order number,
# they don't pay twice. After the sale, only numbered orders are remembered: everything else in a payment
# becomes public on the blockchain.
# This memory is for one process. If you have more, keep it in a database they share.
@app.middleware("http")
async def remember(request: Request, call_next):
    payment = request.headers.get("PAYMENT-SIGNATURE")
    try:
        keys = keys_of(payment)
    except Exception:
        del MutableHeaders(scope=request.scope)["PAYMENT-SIGNATURE"]  # no payment yet, or one that nobody can read
        return await call_next(request)

    async def serve():
        response = await call_next(request)
        return response.status_code, response.raw_headers, b"".join([part async for part in response.body_iterator])

    asked = (payment, str(request.url))
    first = next((orders[key] for key in keys if key in orders), None)
    if first and first[0] != asked:
        return JSONResponse({"error": "this payment or order number is already in use"}, 409)
    if not first:
        first = (asked, asyncio.create_task(serve()))
        orders.update(dict.fromkeys(keys, first))
        first[1].add_done_callback(lambda answer: tidy_up(keys, answer))
    status, headers, body = await asyncio.shield(first[1])
    response = Response(body, status)
    response.raw_headers = headers
    return response


def tidy_up(keys, answer):
    def forget():
        for key in keys:
            orders.pop(key, None)

    status, headers, _ = (500, [], b"") if answer.cancelled() or answer.exception() else answer.result()
    if status == 200 and b"payment-response" in dict(headers) and len(keys) > 1:
        asyncio.get_running_loop().call_later(10 * 60, forget)
    else:
        forget()


def keys_of(payment):
    signed = decode_payment_signature_header(payment)
    paid = signed.payload["authorization"]
    key = (paid["from"] + paid["nonce"]).lower()  # this exists only once
    # A bank could read an unusual payment in another way than we do, and then one payment would look like two.
    names = [name.lower() for name in [*signed.payload, *paid]]
    twice = len(names) > len(set(names))  # such as "nonce" and "Nonce"
    if twice or "permit2Authorization" in signed.payload or not re.fullmatch("0x[0-9a-f]{40}0x[0-9a-f]{64}", key):
        raise ValueError("unusual payment")
    number = extract_payment_identifier(signed)
    return [key, number] if number else [key]


app.add_middleware(  # lets web pages shop here
    CORSMiddleware, allow_origins=["*"], allow_headers=["*"], expose_headers=["PAYMENT-REQUIRED", "PAYMENT-RESPONSE"]
)


@app.get("/menu")
async def read_menu():
    return list(menu)


@app.get("/buy")
async def buy(item: str):
    if item not in menu:
        raise HTTPException(400, "not on the menu")
    return {"item": item, "text": await menu[item]()}


uvicorn.run(app, host="127.0.0.1", port=int(os.environ["PORT"]))

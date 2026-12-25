import os
import time

from flask import Flask, abort, jsonify, request
from x402.http import FacilitatorConfig, HTTPFacilitatorClientSync, PaymentOption
from x402.http.middleware.flask import payment_middleware
from x402.http.types import RouteConfig
from x402.mechanisms.evm.exact import ExactEvmServerScheme
from x402.server import x402ResourceServerSync

NETWORK, PAY_TO = os.environ["NETWORK"], os.environ["PAY_TO"]


def joke():
    return "Why don't jokes take credit cards? The fee is bigger than the punchline."


def poem():
    time.sleep(1.5)  # a good poem takes a moment
    return "Roses are red, a cent is small. No account, no card, no form at all."


def song():
    raise RuntimeError("the song machine is broken")


menu = {"joke": joke, "poem": poem, "song": song}

bank = HTTPFacilitatorClientSync(FacilitatorConfig(url=os.environ["FACILITATOR_URL"]))
till = x402ResourceServerSync(bank).register(NETWORK, ExactEvmServerScheme())
price = RouteConfig(accepts=[PaymentOption(scheme="exact", price="$0.01", network=NETWORK, pay_to=PAY_TO)])

app = Flask(__name__)
payment_middleware(app, routes={"GET /buy": price}, server=till)


@app.get("/menu")
def read_menu():
    return jsonify(list(menu))


@app.get("/buy")
def buy():
    if request.method == "HEAD":
        abort(405)  # otherwise HEAD pays, too, but gets no goods
    item = request.args.get("item")
    if item not in menu:
        return jsonify(error="not on the menu"), 400
    return jsonify(item=item, text=menu[item]())


app.run(host="127.0.0.1", port=int(os.environ["PORT"]))

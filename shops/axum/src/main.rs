//! This shop takes payments without an x402 package. It needs three headers and two questions to the bank.

use std::sync::{Arc, Mutex};
use std::{collections::HashMap, env, time::Duration};

use axum::extract::{OriginalUri, Query, State};
use axum::http::{HeaderMap, HeaderValue, StatusCode};
use axum::response::{IntoResponse, Response};
use axum::{BoxError, Json, Router, middleware::map_response, routing::get};
use base64::prelude::{BASE64_STANDARD, Engine};
use reqwest::Client;
use serde_json::{Value, json};
use tokio::{net::TcpListener, sync::SetOnce, time::sleep};
use uuid::Uuid;

const MENU: [&str; 3] = ["joke", "poem", "song"];

async fn make(item: &str) -> Result<&'static str, BoxError> {
    match item {
        "joke" => Ok("Why don't jokes take credit cards? The fee is bigger than the punchline."),
        "poem" => {
            sleep(Duration::from_millis(1500)).await; // a good poem takes a moment
            Ok("Roses are red, a cent is small. No account, no card, no form at all.")
        }
        "song" => Err("the song machine is broken".into()),
        _ => Err("nobody knows how to make this".into()),
    }
}

fn price() -> Value {
    json!({
        "scheme": "exact",
        "network": env::var("NETWORK").expect("NETWORK"),
        "amount": "10000", // one cent: USDC has six decimals
        "asset": "0x036CbD53842c5426634e7929541eC2318f3dCF7e", // USDC on Base Sepolia
        // The customer signs these, too. (On Base, USDC is called "USD Coin".)
        "extra": { "name": "USDC", "version": "2" },
        "payTo": env::var("PAY_TO").expect("PAY_TO"),
        "maxTimeoutSeconds": 300,
    })
}

fn extensions() -> Value {
    json!({
        // Every price notice has a new ticket on it. The customer's program sends it back together
        // with the payment.
        "pickup-ticket": {
            "info": { "ticket": Uuid::new_v4().to_string() },
            "schema": { "type": "object" },
        },
        "payment-identifier": { // lets customers number their orders
            "info": { "required": false },
            "schema": {
                "$schema": "https://json-schema.org/draft/2020-12/schema",
                "type": "object",
                "properties": {
                    "required": { "type": "boolean" },
                    "id": { "type": "string", "minLength": 16, "maxLength": 128, "pattern": "^[a-zA-Z0-9_-]+$" },
                },
                "required": ["required"],
            },
        },
    })
}

/// Unlike a Response, this can be cloned and given to more than one customer.
type Answer = (StatusCode, HeaderMap, Json<Value>);

fn no(status: StatusCode, error: &str) -> Answer {
    (status, HeaderMap::new(), Json(json!({ "error": error })))
}

struct Shop {
    bank: String,
    http: Client,
    price: Value,
    orders: Mutex<HashMap<String, Arc<Order>>>,
}

impl Shop {
    async fn sell(self: Arc<Self>, order: Arc<Order>, payment: Value) -> Result<Answer, BoxError> {
        let verdict = self.ask("verify", &payment).await?;
        if verdict["isValid"] != true {
            return Ok(self.ask_for_money(&order.url, &verdict["invalidReason"]));
        }

        let item = order.item.as_str();
        if !MENU.contains(&item) {
            return Ok(no(StatusCode::BAD_REQUEST, "not on the menu"));
        }
        let text = make(item).await?; // if this fails, the customer keeps the money

        let receipt = self.collect(&payment).await?;
        let (status, mut headers, body) = if receipt["success"] == true {
            let body = json!({ "item": item, "text": text });
            (StatusCode::OK, HeaderMap::new(), Json(body))
        } else {
            self.ask_for_money(&order.url, &receipt["errorReason"])
        };
        headers.insert("PAYMENT-RESPONSE", pack(&receipt));
        headers.insert("Cache-Control", HeaderValue::from_static("private"));
        Ok((status, headers, body))
    }

    fn ask_for_money(&self, url: &str, error: &Value) -> Answer {
        let notice = json!({
            "x402Version": 2,
            "error": error,
            "resource": { "url": url },
            "accepts": [self.price],
            "extensions": extensions(),
        });
        let mut headers = HeaderMap::new();
        headers.insert("PAYMENT-REQUIRED", pack(&notice));
        let body = json!({ "error": error });
        (StatusCode::PAYMENT_REQUIRED, headers, Json(body))
    }

    /// The bank checks and collects the payments. x402 calls it a facilitator.
    async fn ask(&self, question: &str, payment: &Value) -> Result<Value, BoxError> {
        let url = format!("{}/{question}", self.bank);
        let body = json!({
            "x402Version": 2,
            "paymentPayload": { "x402Version": 2, "accepted": self.price, "payload": payment },
            // This is our own price, not the copy that came with the payment:
            // customers could have changed that.
            "paymentRequirements": self.price,
        });
        let response = self.http.post(url).json(&body).send().await?;
        let status = response.status();
        let answer: Value = response.json().await?;
        if !answer["isValid"].is_boolean() && !answer["success"].is_boolean() {
            return Err(format!("the bank answers {status}").into());
        }
        Ok(answer)
    }

    /// If the bank's answer gets lost, or the money is still on its way, ask again. The payment
    /// was good a moment ago and nobody else is using it, so if it is used up now, that was us:
    /// it's paid. (Only the customer could have cancelled it in that second. If you sell something
    /// expensive, look for the money on the blockchain.)
    async fn collect(&self, payment: &Value) -> Result<Value, BoxError> {
        if let Ok(receipt) = self.ask("settle", payment).await
            && receipt["errorReason"] != "settlement_pending"
        {
            return Ok(receipt);
        }
        let mut receipt = self.ask("settle", payment).await?;
        if receipt["errorReason"] == "invalid_exact_evm_nonce_already_used" {
            receipt["success"] = json!(true);
            receipt.as_object_mut().unwrap().remove("errorReason");
        }
        Ok(receipt)
    }
}

fn pack(data: &Value) -> HeaderValue {
    let text = BASE64_STANDARD.encode(data.to_string());
    text.parse().expect("base64 fits in a header")
}

/// Gives the payment in the header, the keys of the order, and whether the customer sent a ticket or
/// an order number.
fn unpack(headers: &HeaderMap) -> Option<(Value, [String; 2], bool)> {
    let header = headers.get("PAYMENT-SIGNATURE")?;
    let signed: Value = serde_json::from_slice(&BASE64_STANDARD.decode(header).ok()?).ok()?;
    let part = |name| signed["payload"]["authorization"][name].as_str();
    let (from, nonce) = (part("from")?, part("nonce")?);
    let key = format!("{from}{nonce}").to_lowercase(); // this exists only once

    // If the bank read a payment in another way than we do, one payment could look like two. So it
    // only gets these parts of it, and they have to be written as usual.
    let payment = json!({
        "signature": signed["payload"]["signature"],
        "authorization": {
            "from": from,
            "to": part("to"),
            "value": part("value"),
            "validAfter": part("validAfter"),
            "validBefore": part("validBefore"),
            "nonce": nonce,
        },
    });
    if !is_hex(from, 40) || !is_hex(nonce, 64) {
        return None;
    }

    // An order is known by its number. If it has none, by the complete payment.
    let allowed = |c: char| c.is_ascii_alphanumeric() || c == '_' || c == '-';
    let number = signed["extensions"]["payment-identifier"]["info"]["id"]
        .as_str()
        .filter(|id| (16..=128).contains(&id.len()) && id.chars().all(allowed));
    let id = match number {
        Some(number) => format!("{}{number}", from.to_lowercase()),
        None => header.to_str().ok()?.to_owned(),
    };
    let ticket = &signed["extensions"]["pickup-ticket"]["info"]["ticket"];
    let secret = number.is_some() || ticket.is_string();
    Some((payment, [key, id], secret))
}

fn is_hex(text: &str, digits: usize) -> bool {
    text.strip_prefix("0x").is_some_and(|hex| {
        hex.len() == digits && hex.bytes().all(|digit| digit.is_ascii_hexdigit())
    })
}

struct Order {
    keys: [String; 2],
    url: String,
    item: String,
    secret: bool,
    answer: SetOnce<Answer>, // everybody who comes with this order waits for it
}

/// One order, one payment, one answer. If the connection breaks, the customer comes back with the
/// same payment, or starts all over with a new payment for the same order number. Either way, they
/// get what they paid for, and don't pay twice.
/// The payment becomes public on the blockchain. Only a ticket or an order number tells its
/// customer from a stranger, so without one, the shop forgets the order after the sale.
/// This memory is for one process. If you have more, keep it in a database they share.
async fn remember(
    State(shop): State<Arc<Shop>>,
    Query(query): Query<HashMap<String, String>>,
    OriginalUri(uri): OriginalUri,
    headers: HeaderMap,
) -> Answer {
    let host = headers.get("Host").and_then(|host| host.to_str().ok());
    let url = format!("http://{}{uri}", host.unwrap_or_default()); // use https:// behind a TLS proxy
    let Some((payment, keys, secret)) = unpack(&headers) else {
        // no payment yet, or one that nobody can read
        return shop.ask_for_money(&url, &json!("this costs one cent"));
    };

    let order = {
        // Looking for the keys and taking them is one step, so two customers can't both be first.
        let mut orders = shop.orders.lock().unwrap();
        match keys.iter().find_map(|key| orders.get(key)) {
            Some(first) if first.keys[1] == keys[1] && first.url == url => first.clone(),
            Some(_) => {
                let error = "this payment or order number is already in use";
                return no(StatusCode::CONFLICT, error);
            }
            None => {
                let order = Arc::new(Order {
                    keys,
                    url,
                    item: query.get("item").cloned().unwrap_or_default(),
                    secret,
                    answer: SetOnce::new(),
                });
                orders.extend(order.keys.clone().map(|key| (key, order.clone())));
                tokio::spawn(finish(shop.clone(), order.clone(), payment));
                order
            }
        }
    };
    order.answer.wait().await.clone()
}

/// This is a task of its own, so an order goes on when the customer's connection breaks.
async fn finish(shop: Arc<Shop>, order: Arc<Order>, payment: Value) {
    // The sale is one more task: if it panics, the customers still get an answer.
    // Even eprintln! panics, for example when the disk is full.
    let sale = shop.clone().sell(order.clone(), payment);
    let task = tokio::spawn(async { sale.await.inspect_err(|error| eprintln!("{error:?}")) });
    let answer = match task.await {
        Ok(Ok(answer)) => answer,
        _ => no(StatusCode::INTERNAL_SERVER_ERROR, "something broke"),
    };

    let forget = || {
        let mut orders = shop.orders.lock().unwrap();
        for key in &order.keys {
            orders.remove(key);
        }
    };
    let sold = answer.0 == StatusCode::OK;
    if sold && order.secret {
        order.answer.set(answer).unwrap();
        sleep(Duration::from_mins(10)).await;
        forget();
    } else {
        forget(); // before the answer, so the customer can come right back
        order.answer.set(answer).unwrap();
    }
}

/// Lets web pages shop here.
async fn open_to_web_pages(response: Response) -> impl IntoResponse {
    let headers = [
        ("Access-Control-Allow-Origin", "*"),
        ("Access-Control-Allow-Headers", "*"),
        (
            "Access-Control-Expose-Headers",
            "PAYMENT-REQUIRED, PAYMENT-RESPONSE",
        ),
    ];
    (headers, response)
}

#[tokio::main]
async fn main() -> Result<(), BoxError> {
    let shop = Arc::new(Shop {
        bank: env::var("FACILITATOR_URL").expect("FACILITATOR_URL"),
        http: Client::builder().timeout(Duration::from_secs(90)).build()?, // some payments take a while
        price: price(),
        orders: Mutex::default(),
    });
    let buy = get(remember)
        .head(StatusCode::METHOD_NOT_ALLOWED) // otherwise HEAD pays, too, but gets no goods
        .options(StatusCode::NO_CONTENT);
    let app = Router::new()
        .route("/menu", get(Json(MENU)))
        .route("/buy", buy)
        .layer(map_response(open_to_web_pages))
        .with_state(shop);
    let port = env::var("PORT").expect("PORT");
    let listener = TcpListener::bind(format!("127.0.0.1:{port}")).await?;
    axum::serve(listener, app).await?;
    Ok(())
}

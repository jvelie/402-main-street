# This shop takes payments without an x402 package. It needs three headers and two questions to the bank.
require "json"
require "net/http"
require "securerandom"
require "sinatra"

MENU = {
  "joke" => -> { "Why don't jokes take credit cards? The fee is bigger than the punchline." },
  "poem" => lambda do
    sleep 1.5 # a good poem takes a moment
    "Roses are red, a cent is small. No account, no card, no form at all."
  end,
  "song" => -> { raise "the song machine is broken" }
}

PRICE = {
  scheme: "exact",
  network: ENV.fetch("NETWORK"),
  amount: "10000", # one cent: USDC has six decimals
  asset: "0x036CbD53842c5426634e7929541eC2318f3dCF7e", # USDC on Base Sepolia
  extra: {name: "USDC", version: "2"}, # the customer signs these, too (on Base, USDC is called "USD Coin")
  payTo: ENV.fetch("PAY_TO"),
  maxTimeoutSeconds: 300
}
ORDER_NUMBER = { # lets customers number their orders
  info: {required: false},
  schema: {
    "$schema": "https://json-schema.org/draft/2020-12/schema",
    type: "object",
    properties: {
      required: {type: "boolean"},
      id: {type: "string", minLength: 16, maxLength: 128, pattern: "^[a-zA-Z0-9_-]+$"}
    },
    required: ["required"]
  }
}

def sell(request, payment = nil)
  return ask_for_money(request, "this costs one cent") unless payment
  check = ask("verify", payment)
  return ask_for_money(request, check[:invalidReason]) unless check[:isValid]

  item = request.params["item"]
  return [400, {}, {error: "not on the menu"}.to_json] unless MENU.key?(item)
  text = MENU[item].call # if this fails, the customer keeps the money

  receipt = collect(payment)
  headers = {"PAYMENT-RESPONSE" => pack(receipt), "Cache-Control" => "private"}
  return ask_for_money(request, receipt[:errorReason], headers) unless receipt[:success]
  [200, headers, {item:, text:}.to_json]
end

def ask_for_money(request, error, headers = {})
  # Every price notice has a new ticket on it. The customer's program sends it back together with the payment.
  ticket = {info: {ticket: SecureRandom.uuid}, schema: {type: "object"}}
  extensions = {"pickup-ticket": ticket, "payment-identifier": ORDER_NUMBER}
  notice = {x402Version: 2, error:, resource: {url: request.url}, accepts: [PRICE], extensions:}
  [402, {"PAYMENT-REQUIRED" => pack(notice), **headers}, {error:}.to_json]
end

# "m" is base64, and "m0" is base64 without line breaks.
def pack(data) = [data.to_json].pack("m0")
def unpack(text) = JSON.parse(text.unpack1("m"), symbolize_names: true)

# The bank checks and collects the payments. x402 calls it a facilitator.
BANK = ENV.fetch("FACILITATOR_URL")
def ask(question, payment)
  url = URI("#{BANK}/#{question}")
  # This is our own price, not the copy that came with the payment: customers could have changed that.
  signed = {x402Version: 2, accepted: PRICE, payload: payment}
  body = {x402Version: 2, paymentPayload: signed, paymentRequirements: PRICE}.to_json
  # Some payments take a while, so the bank gets 90 seconds.
  response = Net::HTTP.start(url.hostname, url.port, use_ssl: url.scheme == "https", read_timeout: 90) do |http|
    http.post(url.path, body, "Content-Type" => "application/json")
  end
  answer = JSON.parse(response.body, symbolize_names: true)
  return answer if answer in {isValid: true | false} | {success: true | false}
  raise "the bank answers #{response.code}"
end

# If the bank's answer gets lost, or the money is still on its way, ask again. The payment was good a moment
# ago and nobody else is using it, so if it is used up now, that was us: it's paid. (Only the customer could
# have cancelled it in that second. If you sell something expensive, look for the money on the blockchain.)
def collect(payment)
  receipt = ask("settle", payment)
  raise "the money is still on its way" if receipt[:errorReason] == "settlement_pending"
  receipt
rescue
  receipt = ask("settle", payment)
  return receipt if receipt[:errorReason] != "invalid_exact_evm_nonce_already_used"
  receipt.except(:errorReason).merge(success: true)
end

# One order, one payment, one answer. If the connection breaks, the customer comes back with the same payment,
# or starts all over with a new payment for the same order number. Either way, they get what they paid for,
# and don't pay twice.
# The payment becomes public on the blockchain. Only a ticket or an order number tells its customer from a
# stranger, so without one, the shop forgets the order after the sale.
# This memory is for one Puma worker. If you have more, keep it in a database they share.
Order = Data.define(:id, :url, :answer)
ORDERS = {}
LOCK = Mutex.new

def remember(request)
  header = request.env["HTTP_PAYMENT_SIGNATURE"].to_s
  begin
    signed = unpack(header)
    signed => {payload: {signature:, authorization:}}
    authorization => {from: /\A0x\h{40}\z/ => from, nonce: /\A0x\h{64}\z/ => nonce}
    key = (from + nonce).downcase # this exists only once
    # If the bank read a payment in another way than we do, one payment could look like two. So it only gets
    # these parts of it, and they have to be written as usual.
    payment = {signature:, authorization: authorization.slice(:from, :to, :value, :validAfter, :validBefore, :nonce)}
    # An order is known by its number. If it has none, by the complete payment.
    case signed
    in {extensions: {"payment-identifier": {info: {id: /\A[\w-]{16,128}\z/ => secret}}}}
      id = from.downcase + secret
    in {extensions: {"pickup-ticket": {info: {ticket: secret}}}}
      id = header
    else
      id, secret = header, nil
    end
  rescue
    return sell(request) # no payment yet, or one that nobody can read
  end

  # Looking for the keys and taking them is one step: nobody can take a key in between.
  order = LOCK.synchronize do
    ORDERS[key] || ORDERS[id] || begin
      answer = serve(request, payment, [key, id], secret)
      ORDERS[key] = ORDERS[id] = Order.new(id, request.url, answer)
    end
  end
  if order.id == id && order.url == request.url
    order.answer.value # waits until the order is finished
  else
    [409, {}, {error: "this payment or order number is already in use"}.to_json]
  end
end

# Every order has its own thread: it goes on when the customer is gone, and others can wait for its answer.
def serve(request, payment, keys, secret)
  Thread.new do
    Thread.current.report_on_exception = false # Sinatra already reports it
    answer = sell(request, payment)
  ensure
    if answer&.first == 200 && secret
      SOLD << [keys, Time.now + 10 * 60]
    else
      forget(keys) # before the answer goes out, so the customer can come right back
    end
  end
end

def forget(keys) = LOCK.synchronize { keys.each { |key| ORDERS.delete(key) } }

# Forgets sold orders when their ten minutes are over.
SOLD = Queue.new
Thread.new do
  loop do
    keys, time = SOLD.pop
    sleep 1 until Time.now > time
    forget(keys)
  end
end

# Lets web pages shop here.
after do # "before" would miss the queries that Sinatra can't read
  headers "Access-Control-Allow-Origin" => "*",
    "Access-Control-Allow-Headers" => "*",
    "Access-Control-Expose-Headers" => "PAYMENT-REQUIRED, PAYMENT-RESPONSE"
end

options "/buy" do
  204
end

get "/menu" do
  MENU.keys.to_json
end

head "/buy" do # otherwise HEAD pays, too, but gets no goods
  405
end

get "/buy" do
  remember(request)
end

error 400, 500 do # Sinatra says 400 itself if it can't read the query
  {error: (status == 400) ? "not on the menu" : "something broke"}.to_json
end

set :bind, "127.0.0.1"
set :port, ENV.fetch("PORT")
set :default_content_type, "application/json"
set :protection, except: :json_csrf # it would turn away some customers from other websites, after they paid
# Every customer who waits for the bank keeps a thread busy. With a config.ru, this belongs in config/puma.rb.
set :server_settings, Threads: "0:100", workers: 0 # one memory, so one process, whatever WEB_CONCURRENCY says

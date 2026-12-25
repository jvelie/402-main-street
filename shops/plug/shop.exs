# This shop takes payments without an x402 package. It needs three headers and two questions to the bank.
Mix.install([{:bandit, "1.16.0"}, {:plug, "1.21.0"}, {:req, "0.7.5"}])

defmodule Shop do
  def menu, do: ["joke", "poem", "song"]

  defp make("joke"),
    do: "Why don't jokes take credit cards? The fee is bigger than the punchline."

  defp make("poem") do
    # a good poem takes a moment
    Process.sleep(1500)
    "Roses are red, a cent is small. No account, no card, no form at all."
  end

  defp make("song"), do: raise("the song machine is broken")

  defp price do
    %{
      scheme: "exact",
      network: System.fetch_env!("NETWORK"),
      # one cent: USDC has six decimals
      amount: "10000",
      # USDC on Base Sepolia
      asset: "0x036CbD53842c5426634e7929541eC2318f3dCF7e",
      # the customer signs these, too (on Base, USDC is called "USD Coin")
      extra: %{name: "USDC", version: "2"},
      payTo: System.fetch_env!("PAY_TO"),
      maxTimeoutSeconds: 300
    }
  end

  # lets customers number their orders
  @order_number %{
    info: %{required: false},
    schema: %{
      "$schema": "https://json-schema.org/draft/2020-12/schema",
      type: "object",
      properties: %{
        required: %{type: "boolean"},
        id: %{type: "string", minLength: 16, maxLength: 128, pattern: "^[a-zA-Z0-9_-]+$"}
      },
      required: ["required"]
    }
  }

  # Every answer of the shop is a status, headers and a body.
  def sell(payment, item, url) do
    {:ok, check} = ask("verify", payment)

    cond do
      !check["isValid"] -> ask_for_money(check["invalidReason"], url)
      item not in menu() -> {400, [], %{error: "not on the menu"}}
      true -> hand_over(item, payment, url)
    end
  end

  defp hand_over(item, payment, url) do
    # if this fails, the customer keeps the money
    text = make(item)
    receipt = collect(payment)
    headers = [{"payment-response", pack(receipt)}, {"cache-control", "private"}]

    if receipt["success"],
      do: {200, headers, %{item: item, text: text}},
      else: ask_for_money(receipt["errorReason"], url, headers)
  end

  def ask_for_money(error, url, headers \\ []) do
    # Every price notice has a new ticket on it. The customer's program sends it back together with the payment.
    ticket = Base.encode16(:crypto.strong_rand_bytes(16))

    notice = %{
      x402Version: 2,
      error: error,
      resource: %{url: url},
      accepts: [price()],
      extensions: %{
        "pickup-ticket" => %{info: %{ticket: ticket}, schema: %{type: "object"}},
        "payment-identifier" => @order_number
      }
    }

    {402, [{"payment-required", pack(notice)} | headers], %{error: error}}
  end

  defp pack(data), do: data |> JSON.encode!() |> Base.encode64()

  # The bank checks and collects the payments. x402 calls it a facilitator.
  defp ask(question, payment) do
    # This is our own price, not the copy that came with the payment: customers could have changed that.
    signed = %{x402Version: 2, accepted: price(), payload: payment}
    body = %{x402Version: 2, paymentPayload: signed, paymentRequirements: price()}
    # Some payments take a while. The bank gets 50 questions at a time, the others wait in line.
    bank = Req.new(receive_timeout: :timer.seconds(90), finch: [pool_timeout: :infinity])
    url = System.fetch_env!("FACILITATOR_URL") <> "/" <> question

    with {:ok, response} <- Req.post(bank, url: url, json: body, decode_body: false) do
      # Req could read this itself, but only if the bank says that it's JSON.
      case JSON.decode(response.body) do
        {:ok, %{"isValid" => yes} = answer} when is_boolean(yes) -> {:ok, answer}
        {:ok, %{"success" => yes} = answer} when is_boolean(yes) -> {:ok, answer}
        _ -> {:error, "the bank answers #{response.status}"}
      end
    end
  end

  # If the bank's answer gets lost, or the money is still on its way, ask again. The payment was good a moment
  # ago and nobody else is using it, so if it is used up now, that was us: it's paid. (Only the customer could
  # have cancelled it in that second. If you sell something expensive, look for the money on the blockchain.)
  defp collect(payment) do
    case ask("settle", payment) do
      {:error, _lost} -> collect_again(payment)
      {:ok, %{"errorReason" => "settlement_pending"}} -> collect_again(payment)
      {:ok, receipt} -> receipt
    end
  end

  defp collect_again(payment) do
    {:ok, receipt} = ask("settle", payment)

    if receipt["errorReason"] == "invalid_exact_evm_nonce_already_used",
      do: receipt |> Map.delete("errorReason") |> Map.put("success", true),
      else: receipt
  end
end

# One order, one payment, one answer. If the connection breaks, the customer comes back with the same payment,
# or starts all over with a new payment for the same order number. Either way, they get what they paid for,
# and don't pay twice.
# The payment becomes public on the blockchain. Only a ticket or an order number tells its customer from a
# stranger, so without one, the shop forgets the order after the sale.
# This memory is for one server. If you have more, keep it in a database they share.
defmodule Orders do
  use GenServer
  import Plug.Conn

  @in_use {409, [], %{error: "this payment or order number is already in use"}}
  @broken {500, [], %{error: "something broke"}}

  def start_link(_), do: GenServer.start_link(__MODULE__, %{}, name: __MODULE__)

  def remember(conn) do
    item = fetch_query_params(conn).query_params["item"]
    url = request_url(conn)

    with [header] <- get_req_header(conn, "payment-signature"),
         {:ok, json} <- Base.decode64(header),
         {:ok, %{"payload" => payment} = signed} <- JSON.decode(json),
         %{"signature" => signature, "authorization" => authorization} <- payment,
         %{"from" => from, "nonce" => nonce} when is_binary(from) and is_binary(nonce) <-
           authorization,
         # this exists only once
         paid = String.downcase("#{from} #{nonce}"),
         # If the bank read a payment in another way than we do, one payment could look like two. So it only gets
         # these parts of it, and they have to be written as usual.
         parts = Map.take(authorization, ~w(from to value validAfter validBefore nonce)),
         payment = %{signature: signature, authorization: parts},
         true <- paid =~ ~r/\A0x[0-9a-f]{40} 0x[0-9a-f]{64}\z/ do
      # An order is known by its number. If it has none, by the complete payment.
      number = number(signed)
      id = if number, do: String.downcase(from) <> number, else: header
      secret = number || ticket(signed)
      order = %{keys: [paid, id], request: {id, url}, secret: secret, waiting: [], answer: nil}

      sell = fn -> Shop.sell(payment, item, url) end
      GenServer.call(__MODULE__, {order, sell}, :infinity)
    else
      # no payment yet, or one that nobody can read
      _ -> Shop.ask_for_money("this costs one cent", url)
    end
  end

  defp number(%{"extensions" => %{"payment-identifier" => %{"info" => %{"id" => id}}}})
       when is_binary(id) do
    if id =~ ~r/\A[\w-]{16,128}\z/, do: id
  end

  defp number(_), do: nil

  defp ticket(%{"extensions" => %{"pickup-ticket" => %{"info" => %{"ticket" => ticket}}}}),
    do: ticket

  defp ticket(_), do: nil

  @impl true
  def init(orders), do: {:ok, orders}

  # The memory is one process and looks at one message at a time. So nobody can take a key in between, and
  # nobody comes back before their order is forgotten.
  @impl true
  def handle_call({new, sell}, customer, orders) do
    order = Enum.find_value(new.keys, &orders[&1]) || open(new, sell)

    cond do
      order.request != new.request -> {:reply, @in_use, orders}
      order.answer -> {:reply, order.answer, orders}
      true -> {:noreply, put(orders, %{order | waiting: [customer | order.waiting]})}
    end
  end

  # The sale is a process of its own: it goes on if the customer is gone.
  defp open(order, sell) do
    sale = Task.Supervisor.async_nolink(Sales, sell)
    %{order | keys: [sale.ref | order.keys]}
  end

  @impl true
  def handle_info({:forget, keys}, orders), do: {:noreply, Map.drop(orders, keys)}
  def handle_info({:DOWN, ref, _, _, _}, orders), do: finish(orders, orders[ref], @broken)

  def handle_info({ref, answer}, orders) do
    Process.demonitor(ref, [:flush])
    finish(orders, orders[ref], answer)
  end

  defp finish(orders, order, {status, _, _} = answer) do
    Enum.each(order.waiting, &GenServer.reply(&1, answer))

    if status == 200 && order.secret do
      Process.send_after(self(), {:forget, order.keys}, :timer.minutes(10))
      {:noreply, put(orders, %{order | answer: answer})}
    else
      {:noreply, Map.drop(orders, order.keys)}
    end
  end

  defp put(orders, order), do: Map.merge(orders, Map.from_keys(order.keys, order))
end

defmodule Router do
  use Plug.Router

  plug(:open_to_web_pages)
  plug(:match)
  plug(:dispatch)

  get("/menu", do: answer(conn, {200, [], Shop.menu()}))
  get("/buy", do: answer(conn, Orders.remember(conn)))
  options("/buy", do: send_resp(conn, 204, ""))
  match(_, do: send_resp(conn, 404, ""))

  defp answer(conn, {status, headers, body}) do
    conn
    |> merge_resp_headers(headers)
    |> put_resp_content_type("application/json")
    |> send_resp(status, JSON.encode!(body))
  end

  # Lets web pages shop here.
  defp open_to_web_pages(conn, _) do
    merge_resp_headers(conn, [
      {"access-control-allow-origin", "*"},
      {"access-control-allow-headers", "*"},
      {"access-control-expose-headers", "PAYMENT-REQUIRED, PAYMENT-RESPONSE"}
    ])
  end
end

children = [
  Orders,
  {Task.Supervisor, name: Sales},
  {Bandit, plug: Router, ip: :loopback, port: System.fetch_env!("PORT")}
]

# If the memory breaks, the sales stop too: they would take money for goods that nobody gets.
{:ok, _} = Supervisor.start_link(children, strategy: :rest_for_one)
Process.sleep(:infinity)

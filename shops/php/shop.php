<?php

// This shop takes payments without an x402 package. It needs three headers and two questions to the bank.

declare(strict_types=1);

define('MENU', [
    'joke' => fn() => "Why don't jokes take credit cards? The fee is bigger than the punchline.",
    'poem' => function () {
        usleep(1_500_000); // a good poem takes a moment
        return 'Roses are red, a cent is small. No account, no card, no form at all.';
    },
    'song' => fn() => throw new RuntimeException('the song machine is broken'),
]);

define('PRICE', [
    'scheme' => 'exact',
    'network' => getenv('NETWORK'),
    'amount' => '10000', // one cent: USDC has six decimals
    'asset' => '0x036CbD53842c5426634e7929541eC2318f3dCF7e', // USDC on Base Sepolia
    'extra' => ['name' => 'USDC', 'version' => '2'], // customers sign these, too (on Base, USDC is called "USD Coin")
    'payTo' => getenv('PAY_TO'),
    'maxTimeoutSeconds' => 300,
]);
const ORDER_NUMBER = [ // lets customers number their orders
    'info' => ['required' => false],
    'schema' => [
        '$schema' => 'https://json-schema.org/draft/2020-12/schema',
        'type' => 'object',
        'properties' => [
            'required' => ['type' => 'boolean'],
            'id' => ['type' => 'string', 'minLength' => 16, 'maxLength' => 128, 'pattern' => '^[a-zA-Z0-9_-]+$'],
        ],
        'required' => ['required'],
    ],
];

// All answers look like this: [status, headers, data].
function sell(array $payment): array
{
    $check = ask('verify', $payment);
    if (!$check->isValid) {
        return askForMoney($check->invalidReason ?? null);
    }

    $item = $_GET['item'] ?? null;
    if (!in_array($item, array_keys(MENU), true)) {
        return [400, [], ['error' => 'not on the menu']];
    }
    $goods = ['item' => $item, 'text' => MENU[$item]()]; // if this fails, the customer keeps the money
    json_encode($goods, JSON_THROW_ON_ERROR); // the same if we can't send it: JSON only takes UTF-8

    $receipt = collect($payment);
    $headers = ['PAYMENT-RESPONSE' => base64_encode(json_encode($receipt)), 'Cache-Control' => 'private'];
    return $receipt->success ? [200, $headers, $goods] : askForMoney($receipt->errorReason ?? null, $headers);
}

function askForMoney(?string $error, array $headers = []): array
{
    $scheme = empty($_SERVER['HTTPS']) ? 'http' : 'https';
    // Every price notice has a new ticket on it. The customer's program sends it back together with the payment.
    $ticket = ['info' => ['ticket' => bin2hex(random_bytes(16))], 'schema' => ['type' => 'object']];
    $headers['PAYMENT-REQUIRED'] = base64_encode(json_encode([
        'x402Version' => 2,
        'error' => $error,
        'resource' => ['url' => "$scheme://$_SERVER[HTTP_HOST]$_SERVER[REQUEST_URI]"],
        'accepts' => [PRICE],
        'extensions' => ['pickup-ticket' => $ticket, 'payment-identifier' => ORDER_NUMBER],
    ]));
    return [402, $headers, ['error' => $error]];
}

// The bank checks and collects the payments. x402 calls it a facilitator.
function ask(string $question, array $payment): object
{
    $call = curl_init(getenv('FACILITATOR_URL') . "/$question");
    // This is our own price, not the copy that came with the payment: customers could have changed that.
    $signed = ['x402Version' => 2, 'accepted' => PRICE, 'payload' => $payment];
    $body = ['x402Version' => 2, 'paymentPayload' => $signed, 'paymentRequirements' => PRICE];
    curl_setopt_array($call, [
        CURLOPT_HTTPHEADER => ['Content-Type: application/json'],
        CURLOPT_POSTFIELDS => json_encode($body),
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_TIMEOUT => 90, // some payments take a while
    ]);
    $answer = json_decode((string) curl_exec($call));
    if (!is_bool($answer->isValid ?? $answer->success ?? null)) {
        throw new RuntimeException(curl_error($call) ?: 'the bank answers ' . curl_getinfo($call, CURLINFO_HTTP_CODE));
    }
    return $answer;
}

// If the bank's answer gets lost, or the money is still on its way, ask again. The payment was good a moment
// ago and nobody else is using it, so if it is used up now, that was us: it's paid. (Only the customer could
// have cancelled it in that second. If you sell something expensive, look for the money on the blockchain.)
function collect(array $payment): object
{
    try {
        $receipt = ask('settle', $payment);
    } catch (RuntimeException) {
        $receipt = null;
    }
    if (!$receipt || ($receipt->errorReason ?? null) === 'settlement_pending') {
        $receipt = ask('settle', $payment);
        if (($receipt->errorReason ?? null) === 'invalid_exact_evm_nonce_already_used') {
            $receipt->success = true;
            unset($receipt->errorReason);
        }
    }
    return $receipt;
}

// One order, one payment, one answer. If the connection breaks, the customer comes back with the same payment,
// or starts all over with a new payment for the same order number. Either way, they get what they paid for,
// and don't pay twice.
// The payment becomes public on the blockchain. Only a ticket or an order number tells its customer from a
// stranger, so without one, the shop forgets the order after the sale.
function remember(): array
{
    $header = $_SERVER['HTTP_PAYMENT_SIGNATURE'] ?? '';
    $signed = json_decode(base64_decode($header));
    // If the bank read a payment in another way than we do, one payment could look like two. So it only gets
    // these parts of it, and they have to be written as usual.
    $payment = ['signature' => $signed->payload->signature ?? null];
    foreach (['from', 'to', 'value', 'validAfter', 'validBefore', 'nonce'] as $part) {
        $payment['authorization'][$part] = $signed->payload->authorization->$part ?? null;
    }
    ['from' => $from, 'nonce' => $nonce] = $payment['authorization'];
    $key = is_string($from) && is_string($nonce) ? strtolower("$from $nonce") : ''; // this exists only once
    if (!preg_match('/^0x[0-9a-f]{40} 0x[0-9a-f]{64}$/D', $key)) {
        return askForMoney('this costs one cent'); // no payment yet, or one that nobody can read
    }
    $id = $signed->extensions->{'payment-identifier'}->info->id ?? null;
    $number = is_string($id) && preg_match('/^[\w-]{16,128}$/D', $id) ? $id : null;
    $secret = $number ?? $signed->extensions->{'pickup-ticket'}->info->ticket ?? null;
    // An order is known by its number. If it has none, by the complete payment.
    $keys = [$key, $number ? strtolower($from) . $number : $header];
    $request = "$_SERVER[REQUEST_URI] $keys[1]";

    query("DELETE FROM orders WHERE until <= datetime('now')");
    // This takes both keys in one step, or neither if somebody has one of them already. If a process gets killed during
    // an order, its keys are free again after ten minutes. Until then, its customer waits and keeps a process busy.
    $mine = query("INSERT INTO orders (payment, name, request, until) VALUES (?, ?, ?, datetime('now', '+10 minutes'))
        ON CONFLICT DO NOTHING RETURNING id", [...$keys, $request]);
    if (!$mine) {
        $first = query('SELECT id, request, answer FROM orders WHERE payment = ? OR name = ?', $keys);
        if ($first && $first->request !== $request) {
            return [409, [], ['error' => 'this payment or order number is already in use']];
        }
        while ($first && !$first->answer) {
            usleep(50_000);
            $first = query("SELECT id, answer FROM orders WHERE id = ? AND until > datetime('now')", [$first->id]);
        }
        return $first ? json_decode($first->answer) : remember(); // nobody has it any more, so it's our turn
    }

    // Frees the keys at once if PHP itself gives up, for example because it runs out of memory.
    register_shutdown_function(fn() => isset($mine->answer) || query('DELETE FROM orders WHERE id = ?', [$mine->id]));
    try {
        $mine->answer = sell($payment);
    } catch (Throwable $error) {
        error_log((string) $error);
        $mine->answer = [500, [], ['error' => 'something broke']];
    }
    // Without its keys, an order is forgotten. Only those who are waiting for it already know its id.
    $keep = $mine->answer[0] === 200 && $secret ? $keys : [null, null];
    try {
        query("UPDATE orders SET payment = ?, name = ?, answer = ?, until = datetime('now', '+10 minutes')
            WHERE id = ?", [...$keep, json_encode($mine->answer), $mine->id]);
    } catch (PDOException $error) {
        error_log((string) $error); // whoever has paid gets the goods, even if the disk is full
    }
    return $mine->answer;
}

// PHP forgets everything after a request, so the orders are in a small database. Every shop has its own, or play money
// from a test shop could buy real goods. This memory is for one server. If you have more, use a database they share.
function query(string $sql, array $values = []): ?object
{
    static $database = null;
    if (!$database) {
        $rights = umask(0077); // nobody else on this computer can read the file
        $database = new PDO('sqlite:' . sys_get_temp_dir() . '/shop-' . md5(__FILE__ . json_encode(PRICE)) . '.sqlite');
        umask($rights);
        $database->exec('PRAGMA synchronous = OFF'); // faster, but a power cut can break the file: then delete it
        $database->exec('CREATE TABLE IF NOT EXISTS orders (
            id INTEGER PRIMARY KEY AUTOINCREMENT, payment TEXT UNIQUE, name TEXT UNIQUE,
            request TEXT, answer TEXT, until TEXT
        )');
    }
    $statement = $database->prepare($sql);
    $statement->execute($values);
    // This reads to the end, because only then SQLite lets the others in.
    return $statement->fetchAll(PDO::FETCH_OBJ)[0] ?? null;
}

// The web server runs this file for every request. (php -S is for trying things out. A real shop needs PHP-FPM.)
ini_set('display_errors', '0'); // PHP's complaints belong in the log, not in an answer
ini_set('log_errors', '1');
ignore_user_abort(true); // an order goes on when the customer's connection breaks
set_time_limit(0); // some payments take a while
http_response_code(500); // in case it doesn't get to the end
header('Content-Type: application/json');
header('Access-Control-Allow-Origin: *'); // lets web pages shop here
header('Access-Control-Allow-Headers: *');
header('Access-Control-Expose-Headers: PAYMENT-REQUIRED, PAYMENT-RESPONSE');

$path = parse_url($_SERVER['REQUEST_URI'], PHP_URL_PATH);
[$status, $headers, $data] = match ("$_SERVER[REQUEST_METHOD] $path") {
    'GET /menu' => [200, [], array_keys(MENU)],
    'GET /buy' => remember(),
    'OPTIONS /buy' => [204, [], null],
    default => [404, [], ['error' => 'not found']],
};

http_response_code($status);
foreach ($headers as $name => $value) {
    header("$name: $value");
}
echo $data ? json_encode($data) : '';

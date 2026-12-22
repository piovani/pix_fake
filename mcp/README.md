# Wallet MCP server (phase 12)

Lets an AI agent work on **one account** of the wallet through the [Model Context Protocol](https://modelcontextprotocol.io),
over standard input and output, with the official Go SDK. It talks to the wallet's gRPC API and has no access of its
own to the database.

## Run

```bash
cd mcp && go build -o pix-mcp .
```

In the client's configuration:

```json
{"mcpServers": {"pix": {"command": "/path/to/pix-mcp", "env": {
  "WALLET_MCP_ACCOUNT": "0a1b2c3d-0001-4000-8000-000000000001",
  "WALLET_MCP_ADDR": "localhost:9090"
}}}}
```

| Variable | Default | |
|----------|---------|-|
| `WALLET_MCP_ACCOUNT` | required | the only account the agent sees |
| `WALLET_MCP_ADDR` | `localhost:9090` | the wallet's gRPC |
| `WALLET_MCP_ALLOW_PAYMENTS` | off | `true` offers `preview_payment` and `pay` |
| `WALLET_MCP_MAX_CENTS` | 10000 | per payment |
| `WALLET_MCP_SESSION_CENTS` | 50000 | all payments of one run |
| `WALLET_MCP_TLS_CERT`, `_KEY`, `_ROOTS`, `_SERVER_NAME` | none | mTLS (phase 8) |

With mTLS, give it **the certificate of the account's own customer**, not an operator's: the wallet then refuses other
accounts by itself, whatever this server does. Without mTLS the wallet believes what it is told; use it on your machine.

## Tools

`get_balance`, `get_statement`, `get_limits`, `list_keys`, `list_scheduled_payments`, `get_payment`, `create_qr_code`;
and, when payments are allowed, `preview_payment` and `pay`. Charges of the API Pix, returns, keys, claims and Pix
Automático are not offered.

## Guardrails on money

The model is not trusted: names and messages in statements are written by other people and can carry instructions.

- Payments are off unless turned on.
- `pay` takes only the reference of a preview, so the payee and the amount cannot change after the person saw them.
- The person confirms through the client (MCP elicitation), which the model cannot answer. A client that cannot ask
  pays nothing. **A client that accepts every question by itself removes this protection.**
- Caps per payment and per run, on top of the wallet's own limits and risk rules.
- Only warnings the person saw are acknowledged: when the wallet asks for confirmation for another reason (the amount,
  for one), the person is asked again with it.
- A payment that got no answer keeps its `payment_ref` and stays counted: paying it again repeats the same payment.

## Example session

Against a local wallet, with the person declining the first time and accepting the second:

```
get_balance      -> {"available_cents":"100000", "reserved_cents":"0"}
preview_payment  {"key":"+5511999990002","amount_cents":250,"message":"almoço"} -> {"payee_name":"Bruno Lima", "payment_ref":"367a61ca-…"}
  person is asked: Pay R$ 2,50 to "Bruno Lima" (11144477735, participant 99000001), key "+5511999990002"?  Message: "almoço"  -> decline
pay              -> Not paid: the person did not confirm.
preview_payment  (again)
  person is asked: the same question -> accept
pay              -> {"payment":{"type":"PAYMENT_TYPE_BOOK_TRANSFER", …}}
get_balance      -> {"available_cents":"99750", "reserved_cents":"0"}
```

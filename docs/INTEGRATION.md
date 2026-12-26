# Integrating PFC into another panel

This is the stable surface for programs such as [DLLM](https://github.com/dasehe/DLLM). This describes API **2**. `api` is bumped only when a field below changes meaning or disappears; new fields may appear at any time.

## 1. Detect

`GET /api/v1/info` needs no authentication:

```json
{"product": "pfc", "api": 2, "version": "v0.15.0", "host": "pve1",
 "capabilities": ["summary", "history", "alerts", "presets", "embed", "api-tokens"]}
```

The default port is 9876 (HTTP) and, when enabled, 9877 (HTTPS, self-signed: pin its SHA-256).

## 2. Authenticate

An administrator creates a token in **Config -> HTTPS & Integration -> API tokens**. Send it as `Authorization: Bearer <token>`. A read only token is enough to monitor; agent tokens do not work here.

## 3. Monitor

| Request | Returns |
|---|---|
| `GET /api/v1/summary` | `mode` (`bios` or `auto`), `preset`, `fail_safe`, `temps[] {name, temp_c}`, `fans[] {id, name, kind, rpm, pwm_pct, error}`, `alerts[]`, `updated_at` |
| `GET /api/v1/alerts` | `events[] {time, key, message, resolved}`, `active[]` |
| `POST /api/v1/factory-reset` | admin; body `{"confirm":"RESET"}`; back to a new installation |
| `GET /api/v1/history?range=10s\|30s\|1m\|5m\|10m\|30m\|1h\|6h\|24h\|7d` | `samples[] {t, temps{}, rpm{}}` |

Polling every 2-5 seconds is fine. To be told instead of asking, set the webhook address in **Config -> Notifications**.

## 4. Change (administrator token)

| Request | Body |
|---|---|
| `POST /api/v1/mode` | `{"mode": "bios" \| "auto"}` |
| `POST /api/v1/preset` | `{"name": "quiet" \| "balanced" \| "performance" \| "custom"}` |

## 5. Show PFC's own interface inside your panel

1. In PFC, add the panel's origin to **May embed this interface**.
2. Load `https://pfc-host:9877/#embed=1&token=<token>` in an `iframe`.

The token travels in the URL fragment, which is never sent to the server or logged, and the page removes it from the address bar. Use a read only token to show, an administrator token to control. A browser refuses an HTTP frame inside an HTTPS page, so serve both with the same scheme.

To call the API directly from the panel's pages, add its origin to **May call the API from a browser** (CORS; tokens only, never cookies).

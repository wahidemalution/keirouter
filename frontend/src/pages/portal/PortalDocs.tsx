import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { SegmentedControl } from "../../components/ui";
import { portal } from "../../lib/portalRoutes";
import { MANAGEMENT_KEY_WARNING } from "../../lib/tokenKeys";
import { BODY, CopyButton, IdField, PageHeader, PanelCard, TD, TEXT_LINK, TH, THEAD } from "./components";

type Tool = "opencode" | "claude" | "codex" | "hermes";

interface Guide {
  id: Tool;
  name: string;
  blurb: string;
  configPath: string;
  snippet: string;
}

// Snippets mirror the CLI-tool config the backend generates
// (backend/internal/gateway/clitools_snippets.go), with the base URL taken
// from the browser origin and placeholder key/model.
function buildGuides(baseURL: string): Guide[] {
  const claudeBase = baseURL.replace(/\/v1$/, "");
  return [
    {
      id: "opencode",
      name: "OpenCode",
      blurb: "Add Tokenizer as an OpenAI-compatible provider in opencode.json.",
      configPath: "~/.config/opencode/opencode.json",
      snippet: `{
  "provider": {
    "tokenizer": {
      "npm": "@opencode-ai/provider-openai-compatible",
      "name": "Tokenizer",
      "options": {
        "baseURL": "${baseURL}",
        "apiKey": "<YOUR_API_KEY>"
      },
      "models": {
        "provider/model-id": {
          "name": "provider/model-id",
          "modalities": { "input": ["text"], "output": ["text"] }
        }
      }
    }
  },
  "model": "tokenizer/provider/model-id"
}`,
    },
    {
      id: "claude",
      name: "Claude Code",
      blurb: "Claude Code reads env vars from settings.json. No /v1 suffix here; the SDK appends it.",
      configPath: "~/.claude/settings.json",
      snippet: `{
  "hasCompletedOnboarding": true,
  "env": {
    "ANTHROPIC_BASE_URL": "${claudeBase}",
    "ANTHROPIC_AUTH_TOKEN": "<YOUR_API_KEY>"
  }
}`,
    },
    {
      id: "codex",
      name: "Codex CLI",
      blurb: "Write config.toml and auth.json to ~/.codex/.",
      configPath: "~/.codex/config.toml",
      snippet: `model = "provider/model-id"
model_provider = "tokenizer"

[model_providers.tokenizer]
name = "Tokenizer"
base_url = "${baseURL}"
wire_api = "chat"

# ~/.codex/auth.json
# {
#   "auth_mode": "apikey",
#   "OPENAI_API_KEY": "<YOUR_API_KEY>"
# }`,
    },
    {
      id: "hermes",
      name: "Hermes Agent",
      blurb: "Write config.yaml and .env to ~/.hermes/.",
      configPath: "~/.hermes/config.yaml",
      snippet: `model:
  default: "provider/model-id"
  provider: "custom"
  base_url: "${baseURL}"

# ~/.hermes/.env
OPENAI_API_KEY=<YOUR_API_KEY>`,
    },
  ];
}

type Api = "balance" | "pricing" | "packages";

interface ApiDoc {
  id: Api;
  name: string;
  path: string;
  blurb: string;
  curl: string;
  response: string;
  fields: [string, string][];
  notes: string[];
}

// Shapes follow handleKeyUsage/keyBalance (backend/internal/gateway/handlers.go,
// key_balance.go), handlePricing (pricing.go) and handlePortalTokenPackages
// (token_portal.go). The numbers are examples.
function buildApis(baseURL: string): ApiDoc[] {
  return [
    {
      id: "balance",
      name: "Balance",
      path: "/keys/me/usage",
      blurb: "What is left on the key that sends the request: AI PAYG credit or Token Package tokens.",
      curl: `curl ${baseURL}/keys/me/usage \\
  -H "Authorization: Bearer <YOUR_API_KEY>"`,
      response: `// AI PAYG key
{
  "key_id": "key_…",
  "balance": {
    "type": "payg",
    "usd_limit": 40,
    "usd_spent": 23.84,
    "usd_remaining": 16.16,
    "alert": false
  },
  "current_period": { "total_requests": 202, "prompt_tokens": 1830000, "completion_tokens": 210000, "cost_usd": 0.57 },
  "budgets": [ … ],
  "models": [ … ],
  "daily": [ … ]
}

// Token Package key
{
  "balance": {
    "type": "token_package",
    "active": true,
    "expires_at": "2026-12-14T00:00:00Z",
    "days_remaining": 12,
    "tokens_limit": 60000000,
    "tokens_used": 40200000,
    "tokens_remaining": 19800000,
    "rpm_limit": 60,
    "concurrency_limit": 5
  },
  "token_families": [
    {
      "id": "fam_gpt",
      "name": "GPT",
      "active": true,
      "expires_at": "2026-12-14T00:00:00Z",
      "tokens_remaining": 19800000,
      "tokens_used": 40200000,
      "period_tokens": 60000000,
      "models": ["gpt-6", "gpt-6.1"]
    },
    {
      "id": "fam_claude",
      "name": "Claude",
      "active": false,
      "expires_at": "2026-11-20T00:00:00Z",
      "tokens_remaining": 1500000,
      "tokens_used": 8500000,
      "period_tokens": 0,
      "models": ["claude-opus"]
    }
  ],
  "allowed_models": ["gpt-6", "gpt-6.1"],
  "models_source": "token_families"
}`,
      fields: [
        ["balance.type", "payg or token_package, from the key you send."],
        ["balance.usd_remaining", "AI PAYG credit left, in USD. usd_limit is 0 when the key has no credit limit."],
        ["balance.alert", "True once spending passes the key's alert threshold."],
        ["balance.tokens_remaining", "Token Package tokens left, summed over the families that are still active."],
        ["balance.expires_at", "The latest expiry over all families (RFC 3339, UTC)."],
        ["token_families", "Token Package keys only: one entry per family you have bought, active or not. Each family has its own balance and expiry, and tokens never move between families."],
        ["token_families[].active", "False once the family's expiry has passed. Requests to its models are then refused, and its tokens_remaining can no longer be spent."],
        ["token_families[].tokens_used", "Tokens used since this family balance started, across all its periods."],
        ["token_families[].period_tokens", "Tokens granted in the current period, for a share-left figure. 0 for an expired family."],
        ["token_families[].models", "The models this family can call right now. The list can change."],
        ["allowed_models", "For a Token Package key, the models of its active families."],
        ["current_period", "Requests, tokens and cost since the key was created."],
        ["models, daily", "Usage per model and per day for the last 30 days."],
      ],
      notes: [
        "A Token Package key returns no cost fields: its usage is counted in tokens.",
        "Read token_families for a Token Package key. balance and budgets[0] keep one summed figure for older integrations.",
        "The key in the header decides which balance you get. Send the token key to read the package.",
      ],
    },
    {
      id: "pricing",
      name: "Live prices",
      path: "/pricing",
      blurb: "Today's price of each market-priced model this key may call, in USD per 1M tokens.",
      curl: `curl "${baseURL}/pricing?model=provider/model-id" \\
  -H "Authorization: Bearer <YOUR_API_KEY>"`,
      response: `{
  "currency": "USD",
  "unit": "per_1m_tokens",
  "as_of": "2026-12-02T05:41:07Z",
  "models": [
    {
      "model": "provider/model-id",
      "available": true,
      "input_per_m": 0.9,
      "output_per_m": 4.5,
      "cached_input_per_m": 0.09,
      "cache_write_per_m": null,
      "max_input_per_m": 1.2,
      "max_output_per_m": 6,
      "official_input_per_m": 3,
      "official_output_per_m": 15,
      "discount_pct": 68,
      "avg_input_per_m": 0.96,
      "avg_output_per_m": 4.8,
      "avg_window_days": 7,
      "avg_sample_tokens": 51200000
    }
  ]
}`,
      fields: [
        ["model=a,b", "Optional. Names up to 50 models, comma separated. Leave it out to list every model the key may call."],
        ["as_of", "When the prices were last refreshed. They move every few seconds."],
        ["input_per_m, output_per_m", "The price now, what you pay per 1M tokens."],
        ["max_input_per_m, max_output_per_m", "The most a request can cost if it fails over to a pricier seller. null when unknown."],
        ["official_*_per_m", "The model maker's own price, for comparison."],
        ["discount_pct, avg_*", "The average discount and rates actually billed over avg_window_days. null until there is enough traffic."],
        ["available", "False while no seller offers the model or it is paused. Its prices are then null."],
      ],
      notes: [
        "Only market-priced models are listed. Models with a fixed price keep the price shown on the Models page.",
        "Limit: 30 requests per minute per key. Naming only models the key may not call returns 404.",
      ],
    },
    {
      id: "packages",
      name: "Token Packages",
      path: "/token-packages",
      blurb: "The Token Packages on sale now: tokens, days, price and the models each one covers. No API key needed.",
      curl: `curl ${baseURL}/token-packages`,
      response: `{
  "on_sale": true,
  "packages": [
    {
      "id": "pkg_…",
      "name": "100M tokens",
      "kind": "tokens",
      "tokens": 100000000,
      "days": 30,
      "price_idr": 150000,
      "featured": true,
      "rpm_limit": 60,
      "concurrency_limit": 4,
      "family": {
        "id": "fam_…",
        "name": "Family name",
        "models": ["provider/model-id"]
      }
    }
  ],
  "models": ["provider/model-id"],
  "terms_version": "…",
  "rpm_limit": 60,
  "concurrency_limit": 4
}`,
      fields: [
        ["on_sale", "False while Token Packages are not sold. packages is then empty."],
        ["packages[].kind", "tokens adds tokens to a family balance; days adds days to a balance that is still active."],
        ["packages[].tokens, packages[].days", "What the package gives: the token amount and the days the balance stays valid."],
        ["packages[].price_idr", "The price in Indonesian rupiah."],
        ["packages[].family", "The model family the tokens belong to. Tokens can only be spent on that family's models."],
        ["packages[].rpm_limit, packages[].concurrency_limit", "Requests per minute and parallel requests a key gets from this package. null means no limit."],
        ["models", "Every model a Token Package key can call."],
      ],
      notes: [
        "Buy packages on the portal's Buy Package page, or from your server with a management key (below).",
        "No API key is needed, so a site or app can show the list before anyone signs up.",
        "Limit: 60 requests per minute per IP address.",
      ],
    },
  ];
}

interface MgmtRoute {
  method: "GET" | "POST" | "PATCH" | "DELETE";
  path: string;
  purpose: string;
}

// Routes follow the management API of the gateway (token_mgmt_api.go). Every
// one but the public list takes a management key.
const MGMT_ROUTES: MgmtRoute[] = [
  { method: "GET", path: "/token-packages", purpose: "Packages on sale, at normal prices. No key needed." },
  { method: "GET", path: "/token-orders/quote?package_id=", purpose: "Your price for one package: normal price, your discount, rupiah to pay, USD taken from your balance at today's rate, and your balance after." },
  { method: "POST", path: "/token-orders", purpose: "Buy a package from your balance. Send key_id to top up a key, or leave it out to create a new key. Needs an Idempotency-Key header." },
  { method: "GET", path: "/token-orders?cursor=&limit=", purpose: "Your orders, newest first." },
  { method: "GET", path: "/token-keys?q=&cursor=&limit=", purpose: "Your token keys. q searches by name." },
  { method: "GET", path: "/token-keys/{id}", purpose: "One key: tokens left and expiry per family, limits and status." },
  { method: "PATCH", path: "/token-keys/{id}", purpose: "Rename a key. Body {\"name\": \"...\"}, 1 to 80 characters." },
  { method: "POST", path: "/token-keys/{id}/enable", purpose: "Let the key call models again." },
  { method: "POST", path: "/token-keys/{id}/disable", purpose: "Refuse every request with the key until it is enabled." },
  { method: "POST", path: "/token-keys/{id}/rotate", purpose: "Replace the key. Returns the new key once; the old one stops at once." },
  { method: "DELETE", path: "/token-keys/{id}", purpose: "Delete the key. Its remaining tokens are forfeited, not refunded." },
  { method: "GET", path: "/balance", purpose: "Your balance in USD, and in rupiah at today's rate." },
];

const MGMT_ERRORS: [string, string][] = [
  ["insufficient_balance (402)", "Your balance is lower than the price. Nothing was charged."],
  ["token_key_limit (409)", "You hold the most token keys allowed. Top up a key, or ask the admin to raise the limit."],
  ["key_not_found (404)", "No key with that id belongs to you."],
  ["token_key_disabled (409)", "The key to top up is disabled."],
  ["payg_key_disabled (409)", "Your AI PAYG key is disabled, so the balance cannot pay."],
  ["package_not_found (404)", "No package with that id is on sale."],
  ["terms_not_accepted (400)", "terms_version is not the current one from /v1/token-packages."],
  ["idempotency_key_required (400)", "The Idempotency-Key header is missing."],
  ["idempotency_conflict (409)", "That Idempotency-Key was already used with a different body."],
  ["not_on_sale, rate_unavailable (503)", "Packages are not sold right now, or there is no exchange rate. Try again later."],
  ["management_key_required (403)", "The request used a PAYG or token key. Use a management key."],
];

function buildBuyExample(baseURL: string): { curl: string; response: string } {
  return {
    curl: `curl ${baseURL}/token-orders \\
  -H "Authorization: Bearer <MANAGEMENT_KEY>" \\
  -H "Content-Type: application/json" \\
  -H "Idempotency-Key: order-2026-12-08-0001" \\
  -d '{"package_id": "pkg_…", "name": "customer-a", "terms_version": "…"}'`,
    response: `{
  "order": {
    "id": "ord_…",
    "package_id": "pkg_…",
    "package_name": "100M tokens",
    "source": "api",
    "pay_method": "balance",
    "normal_idr": 150000,
    "discount_pct": 10,
    "amount_idr": 135000,
    "balance_usd": 8.4375,
    "status": "completed",
    "token_key_id": "key_…",
    "created_at": "2026-12-08T03:12:45Z",
    "paid_at": "2026-12-08T03:12:45Z"
  },
  "key": "sk-…"
}`,
  };
}

const METHOD_TONE: Record<MgmtRoute["method"], string> = {
  GET: "text-link",
  POST: "text-ok",
  PATCH: "text-warn",
  DELETE: "text-bad",
};

/** The management API: buying and managing token keys from your own server. */
function ManagementApiPanel({ baseURL }: { baseURL: string }) {
  const buy = useMemo(() => buildBuyExample(baseURL), [baseURL]);
  return (
    <PanelCard
      title="Token Package API"
      subtitle="Buy packages from your balance and manage your token keys from your own server."
    >
      <p role="note" className="border-t border-line bg-warn/10 px-4 py-4 text-[14px] leading-relaxed text-fg lg:px-6">
        {MANAGEMENT_KEY_WARNING}
      </p>
      <div className="space-y-2 border-t border-line px-4 py-4 text-[13px] leading-relaxed text-fg-muted lg:px-6">
        <p>
          Send a management key as the bearer token. Create one on the{" "}
          <Link to={portal("/token/management-keys")} className={TEXT_LINK}>Management keys</Link> page. It works only on
          the routes below: model requests refuse it, and these routes refuse PAYG and token keys.
        </p>
      </div>
      <div className="overflow-x-auto">
        <table className="w-full min-w-[640px] text-[13px]">
          <thead className={THEAD}>
            <tr>
              <th scope="col" className={`${TH} text-left`}>Route</th>
              <th scope="col" className={`${TH} text-left`}>What it does</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-line">
            {MGMT_ROUTES.map((r) => (
              <tr key={`${r.method} ${r.path}`}>
                <td className={`${TD} whitespace-nowrap align-top font-mono text-[12.5px]`}>
                  <span className={`inline-block w-14 font-semibold ${METHOD_TONE[r.method]}`}>{r.method}</span>
                  <span className="text-fg">/v1{r.path}</span>
                </td>
                <td className={`${TD} align-top leading-relaxed text-fg-muted`}>{r.purpose}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <div className="flex min-h-11 flex-wrap items-center gap-x-3 border-t border-line px-4 py-2.5 text-[13px] lg:px-6">
        <span className="text-fg-muted">Example: buy a package for a new key</span>
      </div>
      <CodeBlock code={buy.curl} copyLabel="Copy request" />
      <CodeBlock code={buy.response} copyLabel="Copy example" />
      <dl className="divide-y divide-line border-t border-line">
        {MGMT_ERRORS.map(([name, text]) => (
          <div key={name} className="grid gap-1 px-4 py-3 sm:grid-cols-[minmax(0,240px)_1fr] sm:gap-6 lg:px-6">
            <dt className="font-mono text-[12.5px] text-fg [overflow-wrap:anywhere]">{name}</dt>
            <dd className="text-[13px] leading-relaxed text-fg-muted">{text}</dd>
          </div>
        ))}
      </dl>
      <ul className="space-y-1.5 border-t border-line px-4 py-4 text-[13px] leading-relaxed text-fg-muted lg:px-6">
        {[
          "key in the response is the new key's plaintext. It is sent only when a purchase creates a key, and on rotate. Store it then; the portal can show it again.",
          "Send the same Idempotency-Key to retry a purchase safely: you get the first order back and pay once. Use a new one for every new purchase.",
          "Payment comes from your balance only. If it is too low the purchase is refused; there is no partial payment.",
          "Your discount, if the admin gave you one, is already in the quote and the order. Public prices stay normal.",
          "Lists return up to 50 items (limit up to 100) and next_cursor. Pass it as cursor for the next page; it is empty on the last one.",
          "Errors use the usual shape {\"error\": {\"code\", \"message\"}}. Read code, not message.",
          "Limit: 60 requests per minute per management key.",
        ].map((n) => (
          <li key={n} className="flex gap-2">
            <span aria-hidden="true" className="font-mono text-fg-muted">-</span>
            <span>{n}</span>
          </li>
        ))}
      </ul>
    </PanelCard>
  );
}

/** A code block with its copy button. */
function CodeBlock({ code, copyLabel }: { code: string; copyLabel: string }) {
  return (
    <div className="relative border-t border-line">
      <div className="absolute right-1.5 top-1.5 z-10 bg-surface lg:right-3">
        <CopyButton value={code} label={copyLabel} />
      </div>
      <pre className="max-h-[420px] overflow-auto px-4 py-5 pr-14 font-mono text-[13px] leading-relaxed text-fg lg:px-6 lg:pr-14">
        <code>{code}</code>
      </pre>
    </div>
  );
}

function ApiPanel({ baseURL }: { baseURL: string }) {
  const apis = useMemo(() => buildApis(baseURL), [baseURL]);
  const [active, setActive] = useState<Api>("balance");
  const api = apis.find((a) => a.id === active) ?? apis[0];

  return (
    <PanelCard
      title="API"
      subtitle={api.blurb}
      action={
        <SegmentedControl<Api>
          label="API"
          value={active}
          onChange={setActive}
          options={apis.map((a) => ({ value: a.id, label: a.name }))}
        />
      }
    >
      <div className="flex min-h-11 flex-wrap items-center gap-x-3 border-t border-line px-4 py-2.5 text-[13px] lg:px-6">
        <span className="font-mono font-semibold text-link">GET</span>
        <code className="min-w-0 break-all font-mono text-[13px] text-fg">/v1{api.path}</code>
      </div>
      <CodeBlock code={api.curl} copyLabel="Copy request" />
      <CodeBlock code={api.response} copyLabel="Copy example" />
      <dl className="divide-y divide-line border-t border-line">
        {api.fields.map(([name, text]) => (
          <div key={name} className="grid gap-1 px-4 py-3 sm:grid-cols-[minmax(0,240px)_1fr] sm:gap-6 lg:px-6">
            <dt className="font-mono text-[12.5px] text-fg [overflow-wrap:anywhere]">
              {name.split(", ").map((n) => (
                <span key={n} className="block">{n}</span>
              ))}
            </dt>
            <dd className="text-[13px] leading-relaxed text-fg-muted">{text}</dd>
          </div>
        ))}
      </dl>
      <ul className="space-y-1.5 border-t border-line px-4 py-4 text-[13px] leading-relaxed text-fg-muted lg:px-6">
        {api.notes.map((n) => (
          <li key={n} className="flex gap-2">
            <span aria-hidden="true" className="font-mono text-fg-muted">-</span>
            <span>{n}</span>
          </li>
        ))}
      </ul>
    </PanelCard>
  );
}

export function PortalDocsPage() {
  const baseURL = useMemo(() => `${window.location.origin}/v1`, []);
  const guides = useMemo(() => buildGuides(baseURL), [baseURL]);
  const [active, setActive] = useState<Tool>("opencode");
  const guide = guides.find((g) => g.id === active) ?? guides[0];

  return (
    <div className="tk-page">
      <PageHeader
        title="Docs"
        subtitle="Connect your coding agents and CLI tools, and read your balance, live prices and Token Packages from the API, and buy packages from your own server."
      />

      <PanelCard title="Endpoint">
        <div className={`space-y-3 ${BODY}`}>
          <IdField value={baseURL} />
          <p className="text-[14px] leading-relaxed text-fg-muted">
            Use your API key (from the{" "}
            <Link to={portal("/key")} className={TEXT_LINK}>AI PAYG Overview</Link>{" "}
            page) as the bearer token. Replace <code className="font-mono text-[12.5px] text-fg">provider/model-id</code> with a model from the{" "}
            <Link to={portal("/models")} className={TEXT_LINK}>Models</Link> page.
          </p>
        </div>
      </PanelCard>

      <PanelCard
        title={guide.name}
        subtitle={guide.blurb}
        action={
          <SegmentedControl<Tool>
            label="Tool"
            value={active}
            onChange={setActive}
            options={guides.map((g) => ({ value: g.id, label: g.name }))}
          />
        }
      >
        <div className="flex min-h-11 flex-wrap items-center justify-between gap-x-4 border-t border-line px-4 py-2.5 text-[13px] lg:px-6">
          <span className="text-fg-muted">Config file</span>
          <code className="font-mono text-[13px] text-fg">{guide.configPath}</code>
        </div>
        <CodeBlock code={guide.snippet} copyLabel="Copy snippet" />
      </PanelCard>

      <ApiPanel baseURL={baseURL} />

      <ManagementApiPanel baseURL={baseURL} />
    </div>
  );
}

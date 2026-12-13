# An OAuth proxy in front of memini

memini authenticates with bearer API keys and has no OAuth. Hosts that connect to a remote MCP server on a user's behalf, ChatGPT and per-user Claude connectors among them, expect the server to run OAuth: the user signs in, and the host presents a token issued for that user. This page describes the pattern for putting an OAuth proxy between those hosts and memini, using only what memini already has. It is a pattern, not a supported component: memini ships no proxy, and nothing here has been tested against a live host.

If one person uses the connector, you may not need OAuth at all. Claude's custom connector form has a **Request headers** section for fixed credentials, so a connector can send `Authorization: Bearer <memini key>` on every request; everyone who uses that connector then shares the one key. Check whether your host offers the same before building a proxy.

## What the hosts require

OpenAI's documentation builds on the [MCP authorization specification](https://modelcontextprotocol.io/specification/2025-11-25/basic/authorization) (2025-11-25; the 2026-07-28 revision keeps the same discovery rules), and Claude's connector form offers the same client-registration choices:

- **Public HTTPS.** Claude's custom connectors are reached from Anthropic's cloud, not from the user's machine, so the endpoint must be reachable from the internet. OpenAI's documentation asks for an HTTPS endpoint.
- **Protected resource metadata (RFC 9728).** The MCP server answers an unauthenticated request with `401` and `WWW-Authenticate: Bearer resource_metadata="https://…/.well-known/oauth-protected-resource"`, or serves that document at `/.well-known/oauth-protected-resource` (or the same path followed by the MCP endpoint's path). The document names the authorization server(s) in `authorization_servers`, and `resource` is the server's canonical HTTPS URL.
- **Authorization server metadata (RFC 8414 or OpenID discovery)** with the authorization-code flow and PKCE. OpenAI's documentation states that a server whose metadata does not list `S256` in `code_challenge_methods_supported` is not supported.
- **Client registration.** ChatGPT prefers a Client ID Metadata Document (CIMD) when the authorization server advertises `client_id_metadata_document_supported`, and can use dynamic client registration (`registration_endpoint`) or a predefined client. Claude's connector form offers the same three: "Use Claude's published identity", "Register automatically", or "Use your own OAuth client".
- **Redirect URIs.** ChatGPT uses `https://chatgpt.com/connector_platform_oauth_redirect` when the authorization server meets its issuer-identification requirements, otherwise `https://chatgpt.com/connector/oauth/{callback_id}`; copy the exact value from the connector's management page. Anthropic's connector setup guides give `https://claude.ai/api/mcp/auth_callback` as Claude's callback URL.
- **Audience.** Clients send the `resource` parameter (RFC 8707), and the MCP server must accept only tokens issued for it. Passing the host's token through to a downstream API is forbidden by the specification.

Sources: the MCP authorization specification (2025-11-25 and 2026-07-28), OpenAI's developer documentation on authentication for ChatGPT apps (`developers.openai.com/plugins/build/auth`), and the Claude Help Center articles on custom connectors. Re-check them before building: all three change.

## The shape of the proxy

```
ChatGPT / Claude ──HTTPS + OAuth token──▶ proxy ──HTTP + memini key──▶ memini /mcp
                                           │
                                           └── your identity provider (sign-in, tokens)
```

The proxy is the OAuth protected resource. memini stays a bearer-key service behind it. On the usual Kubernetes deployment from the Helm chart, run the proxy in the cluster, publish it through your ingress on its own host name next to memini's, and point it at memini's Service; laptops' plugins keep using memini's own HTTPS URL and their API keys:

1. Serve `/.well-known/oauth-protected-resource` (and the `/mcp`-suffixed variant) itself, pointing at your identity provider, and answer unauthenticated `/mcp` requests with the `401` and `WWW-Authenticate` header above. Do not forward these: memini answers every discovery and registration path (`/.well-known/oauth-protected-resource`, `/.well-known/oauth-authorization-server`, `/.well-known/openid-configuration`, each with any suffix, and `POST /register`) with a `404` that says it does not use OAuth, and its own `401` carries `WWW-Authenticate: Bearer realm="memini"` with no `resource_metadata`.
2. On each `/mcp` request, validate the host's token: signature, expiry, issuer, and an audience equal to the proxy's `resource` URL.
3. Map the token's subject to one memini API key, and replace `Authorization` with `Bearer <that key>`. The host's token never reaches memini.
4. Remove any `X-Memini-Namespace` and `X-Memini-Home` the host sent, unless you mean to let users choose, and forward to memini's `/mcp` without buffering the response (see [TLS and reverse proxies](../operations/production.md#tls-and-reverse-proxies)).

The authorization server is your identity provider; the proxy only needs to be the resource server. Most of the work is the mapping table in step 3.

## Mapping a user to a key and a namespace

Give each user their own named key. A shared key with a per-user `X-Memini-Namespace` set by the proxy does not separate users: by default any key can address any namespace ([keys are identity, not isolation](../api-keys.md#keys-are-identity-not-isolation)), and several MCP tools take a `namespace` argument that the model chooses. What separates users is a key with a namespace allowlist:

```console
$ curl -X POST "$MEMINI_BASE_URL/v1/keys" -H "Authorization: Bearer $ADMIN_KEY" \
    -d '{"name":"alice","default_namespace":"personal/alice","home":"personal/alice","namespaces":["personal/alice"]}'
```

where `$ADMIN_KEY` is `MEMINI_API_KEY` or a named key with `admin: true`, against the same HTTPS URL the plugins use. On a single-binary install, `memini key add alice --default-namespace personal/alice --home personal/alice --namespaces personal/alice` on the server's machine does the same.

- `--namespaces` limits the key to `personal/alice` and everything below it. A request header or a tool `namespace` argument outside it is refused: HTTP 403 on the header, an error result (`is outside the namespaces API key "alice" is limited to`) on the tool argument. See [what is refused](../api-keys.md#what-is-refused).
- `--default-namespace` is the namespace used when no `X-Memini-Namespace` header arrives, which is the normal case for a connector.
- `--home` binds the user's personal namespace: it is merged into recall, and it wins over any `X-Memini-Home` header.

For a team namespace as well, list both (`"namespaces": ["personal/alice", "acme/team"]`) and pick which one is the default. Store each user's secret in the proxy's mapping; `POST /v1/keys/alice/rotate` (or `memini key add alice` on the server's machine) replaces it. Keys can also come from `MEMINI_API_KEYS_FILE`, which the Helm chart can mount from a Secret (read once at boot). Set `"read_only": true` for users who should only recall.

Keep the admin `MEMINI_API_KEY` out of the proxy. It is never restricted, and an admin key cannot carry an allowlist.

## What memini does not do

- No OAuth or OpenID endpoints, no token validation, no dynamic client registration, no CIMD. The proxy and your identity provider do all of it.
- No user accounts. memini knows keys; creating a key when a new user first signs in is the proxy's job (with an admin credential kept separate from the request path), or yours by hand.
- No isolation for keys without an allowlist, and partial isolation with one. A restricted key still reads durable memories from parents of its namespace, links an unrestricted key created, and its bound home ([what a restricted key can still read](../api-keys.md#what-a-restricted-key-can-still-read-outside-its-allowlist)). For tenants who must share nothing, run separate memini instances.
- A server older than the allowlist feature ignores it. Check every replica runs a release with it before relying on it ([upgrading](../operations/upgrading.md#a-key-can-be-limited-to-namespaces)).
- No TLS. memini serves plain HTTP; the proxy terminates TLS.

Native OAuth in memini is deferred until someone needs it more than this pattern provides.

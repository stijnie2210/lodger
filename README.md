# Lodger

Lodger is a small web UI for people who rent a slice of someone else's cloud. Your provider gives you a group, a quota and API credentials; Lodger runs on your own machine with those credentials and lets you create a machine, follow it while it boots and copy the SSH command to reach it. You don't need to know what a template, a context or an address range is, and your provider doesn't have to install anything.

The first engine is OpenNebula. Incus and Proxmox are planned.

## Status

Early. The whole flow works against the built-in demo engine. The OpenNebula adapter has unit tests on XML fixtures but has **not yet run against a real OpenNebula**, and 6.10 in particular is unverified (see [Verifying on OpenNebula 6.10](#verifying-on-opennebula-610)).

## Try it

Requirements: Go 1.27 and Node 24.

```sh
make build
./lodger -demo
```

Open http://127.0.0.1:7878. The demo has a public, a private and a MAC-only network, a 16 CPU / 32 GB quota and a few machines, one of which failed while booting. It offers the public keys in `~/.ssh/*.pub`.

## Use it with OpenNebula

```sh
echo 'username:password' > ~/.one/one_auth
chmod 600 ~/.one/one_auth
./lodger -endpoint https://cloud.example.net/RPC2
```

| Flag | Default | |
|---|---|---|
| `-addr` | `127.0.0.1:7878` | Where the web UI listens |
| `-endpoint` | none, required | OpenNebula XML-RPC endpoint. Lodger ignores `ONE_XMLRPC` on purpose, so a variable you exported for the CLI never points it at a cloud you didn't name |
| `-auth` | `$ONE_AUTH`, else `~/.one/one_auth` | File with `user:password` |
| `-demo` | off | Use the demo engine instead |

On start Lodger logs the OpenNebula version it connected to.

Lodger acts with your cloud credentials and can delete any machine your account may delete, including machines other people in your group made. Point it at a test cloud first. It only answers requests for its own host name (against DNS rebinding) and refuses cross-origin writes, but anyone who can reach the port can act as you. Keep it on localhost.

## What Lodger does for you on OpenNebula

- **Machines get an address.** If the first free address range on a network is MAC-only, OpenNebula hands out a MAC without an IP. Lodger pins the NIC to the first range that has IPs, and greys out networks that can't give an address at all.
- **The template's context survives.** Passing your own `CONTEXT` when instantiating replaces the template's whole context. Lodger merges instead: it keeps the template's keys, drops `ETHx_*` of the NIC it replaces, and sets `NETWORK=YES`, your chosen key and `SET_HOSTNAME`.
- **Escaping is safe.** The extra template goes over the API as XML, because the string form in the Go client escapes values with both quotes and newlines wrongly.
- **Quota is the tightest of user and group**, with `-1` resolved to the default quota and `-2` as unlimited. Sizes that don't fit are shown, struck through, with the reason.

## Verifying on OpenNebula 6.10

Test against a miniONE pinned to 6.10, not the latest 7.x, before counting on 6.10 tenants. Check as a normal user in a group with quotas, not as `oneadmin`:

- [ ] `template.instantiate` accepts the extra template as XML
- [ ] a non-admin user may set `AR_ID` on a NIC
- [ ] `vmpool.infoextended` returns NIC addresses and the history record
- [ ] `user.info` with id `-1` returns the current user, and a normal user may read their own group (for group quota)
- [ ] quota values `-1` and `-2` mean default and unlimited, as assumed
- [ ] the client from OpenNebula 7.4.1 talks to a 6.10 server for all calls above

## Development

```sh
make dev-api    # demo engine on :7878
make dev-web    # Vite on :5173, proxies /api to :7878
make test       # Go tests and the TypeScript check
```

The Go code is in `internal/`: `cloud` is the engine-neutral model, `opennebula` and `demo` are engines, `server` is the HTTP API. The web UI is in `web/` (Vue 3, TypeScript, Vite) and is embedded in the binary from `web/dist`.


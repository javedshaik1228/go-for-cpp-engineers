# Security notes

`payd` is a teaching service, but it's built the way you'd defend in a design
review. These are the rules the code follows, and the places where it's
deliberately simplified.

## What the code does

API keys are stored hashed
:   The merchant directory keeps `SHA-256(key)` only. Lookups hash the
    presented key and compare with `crypto/subtle.ConstantTimeCompare`, so
    response timing doesn't leak how much of a key matched. High-entropy
    random keys make a plain SHA-256 appropriate. Passwords would need a slow
    KDF instead.

Merchants only see their own data
:   Every query is scoped by the authenticated merchant ID. There's no
    endpoint that takes an account or merchant ID from the client, which
    closes the classic insecure-direct-object-reference hole.

The admin listener is local only
:   `/metrics`, `/livez`, `/readyz` and `/debug/pprof/` bind to `127.0.0.1`.
    pprof can dump heap contents and burn CPU on demand. It must never be
    reachable from the internet. In Kubernetes, probes reach it through the
    pod network namespace, not a public Service.

Webhooks are signed per merchant
:   Each merchant has its own HMAC secret. Signatures cover a timestamp plus
    the raw body, receivers reject stale timestamps, and comparison is
    constant time.

No card data
:   Requests carry opaque `source` tokens. Nothing in `payd` stores, logs or
    forwards a card number, so the service stays out of PCI DSS scope by
    design.

Input is bounded
:   Request bodies are capped, unknown JSON fields are rejected, server
    timeouts (`ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`,
    `IdleTimeout`) stop slow-client attacks, and per-merchant rate limits cap
    load.

Fault injection can't ship by accident
:   The Day 41 chaos hooks only compile under the `chaos` build tag.

Containers run unprivileged
:   The Day 41 image is distroless, static and non-root, with a read-only root
    filesystem in the pod spec.

## Deliberate simplifications

The simulators are unauthenticated
:   `cmd/sim` stands in for banks and risk vendors on localhost. Real
    acquirer links use mTLS at minimum. Day 25 has an optional stretch that adds
    it with a test certificate authority.

Secrets come from flags and environment variables
:   Fine for local runs. In production they'd come from a secret manager and
    be rotated. The Day 41 manifests show where a Kubernetes Secret plugs in.

Logs aren't scrubbed by a central filter
:   The code avoids logging secrets, keys and request bodies at the call
    sites instead.

package router

const transfersPath = "/transfers"

// How long a client should wait before retrying a transfer that found its wallet
// busy (503). The retry must reuse the idempotency key.
const retryAfterSeconds = "1"

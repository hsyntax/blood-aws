[blood-aws](../README.md)

# Signed Lambda calls over HTTPS loopback

Run `make bench` from the checkout root with Git, Bash and Make installed.
The [runner](../tests/bench/run.sh)
stages the current SDK in a temporary Git workspace and runs a release-mode
Blood test. With the Boiler shim, the test and the Python server both run on
the worker. Use the workspace's Blood 0.0.24 toolchain, Clang, libcurl with
SigV4 support and development headers, Python 3 and OpenSSL. The client
uses synthetic session credentials and connects only to `127.0.0.1`.

The [benchmark](../tests/bench/bench_tests.blood) calls the generated
`aws.lambda.Lambda.list_functions` with `MaxItems=1`. Both configurations use
the pooled libcurl HTTP/1.1 transport. The Blood signer uses
`aws.Signer.SigV4` with `aws.curl.Configured`. The libcurl signer uses
`aws.curl.SigV4` with `aws.curl.Signed`. The Blood signer uses unaudited
`std.crypto`. See the [transport guide](../sdk/transport/README.md) for
signer support and limitations.

Each signer gets five rounds, alternating which goes first. A round opens
one TLS connection to a fresh [peer](../tests/bench/bench.py), warms it
with 10 calls, then measures 500 sequential calls. The client checks the
decoded pagination marker. After the pool closes, the peer checks the
request count and independently verifies every signature. A bad signature,
a reconnect or an unexpected response fails the run. There is no timing
threshold.

Each round reports mean microseconds per call. The summary gives the
median of the five means. Timing includes request encoding, signing,
transport, the Python peer and JSON decoding. It excludes startup, the
TLS handshake, signature verification at the peer and AWS network or
service latency. Compare repeated runs on the same worker and toolchain.
Concurrent builds increased both the elapsed time and the spread between
rounds on Boiler. Run the benchmark alone for timing comparisons.
The earlier SDK's HTTP benchmark used a different workload and transport.

## Example run

On 2026-12-26, `make bench` on Blood Boiler in us-west-2 with Blood 0.0.23
reported the following microseconds per call.

| SigV4 signer | Round 1 | Round 2 | Round 3 | Round 4 | Round 5 | Median |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Blood | 103.082 | 103.456 | 102.382 | 102.402 | 102.095 | 102.402 |
| libcurl | 116.509 | 116.578 | 116.316 | 117.549 | 116.136 | 116.509 |

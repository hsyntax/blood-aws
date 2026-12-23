[blood-aws](../README.md)

# Loopback benchmarks

![Median microseconds per ListFunctions call on HTTP loopback. curl 106.47, native 81.50.](../assets/benchmark.svg)

The [harness](../tests/loopback.py) measures signed `ListFunctions` calls
over one warm HTTP/1.1 connection. Timing includes local signing, JSON
decoding and a Python peer. It excludes TLS handshakes, internet latency
and AWS processing. Use these numbers to track local regressions.

## Reproduce

Install Python 3, Make and libcurl development headers. Run these commands
from the SDK checkout.

```sh
blood pkg fetch
make bench
```

The harness alternates which backend goes first. Each run warms up with
ten calls and then measures 500 sequential requests using synthetic
credentials. The five round columns show averages in microseconds per call.
The chart shows the median of the five averages from a Linux x86-64
Blood Boiler run with libcurl 8.5.

| Backend | Round 1 | Round 2 | Round 3 | Round 4 | Round 5 | Median |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| curl | 106.38 | 106.47 | 107.69 | 105.87 | 106.79 | 106.47 |
| native | 81.50 | 82.05 | 81.18 | 81.51 | 81.07 | 81.50 |

For a correctness check without timing, use [make loopback](verification.md).
Keep the experimental native backend out of production.

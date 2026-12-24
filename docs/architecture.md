[blood-aws](../README.md)

# Architecture

Choose one `aws.Transport` layer at the composition root. All service calls
stay the same. Backends never switch automatically.

| Backend | Use | What the application brings in |
| --- | --- | --- |
| [aws.curl](../aws/curl) | Production-oriented HTTPS and SigV4 | libcurl with AWS SigV4 support, the small [C bridge](../aws/curl/transport.c) and the shared live runtime |
| [aws.native](../aws/native) | Experimental interoperability and performance work | Blood HTTP, TLS, cryptography and the shared live runtime. No SDK C sources or external TLS library |
| [aws.mock](../aws/mock) | Deterministic tests | A scripted transport and request recorder. No credential lookup, clock, network or live runtime |

**Do not use the native backend in production.** Blood's TLS and cryptographic
implementations are pre-alpha and unaudited. Use synthetic or disposable test
credentials. The curl backend delegates signing and HTTPS to libcurl. The SDK
itself is new and has not had an independent security audit.

## Request path

```mermaid
flowchart TD
    App["Application code"] --> Clients["Typed Blood services and protocol codecs"]
    Clients --> T["aws.Transport"]
    T --> Mock["aws.mock.Backend<br/>script and recorder"]
    T --> Runtime["aws.runtime<br/>endpoints, deadline, retry policy"]
    Runtime --> Credentials["aws.CredentialProvider<br/>environment, ECS or IMDSv2"]
    Runtime --> Attempt["aws.runtime.Attempt"]
    Attempt --> Curl["aws.curl.Signed<br/>pooled libcurl handles"]
    Attempt --> Native["aws.native.Signed<br/>Blood SigV4 and pooled HTTP reactor"]
    Curl --> AWS["Regional AWS endpoint"]
    Native --> AWS
```

[Core](../aws/core) defines request and response types, endpoint validation, pure
encoding and signing helpers, backoff calculations and structured errors.
[Runtime](../aws/runtime) resolves credentials and runs attempts. Service clients
own protocol serialization, response decoding, replay eligibility and response
limits. The only C file binds the variadic curl API and bounded callbacks.
It has no service routing, environment lookup, controller actions or business
logic. The native and mock executables use the normal Blood runtime, which
links system libc on Linux.

## Code generation

The [Smithy generator](codegen.md) runs in its own workspace. Selected service
operations become regular Blood types and protocol functions. One generated
`Client` and `Live()` layer per service use the shared `aws.Transport` interface.
The compiler can build consumers from the SDK packages alone.

## Adding a service

To add a service, register its regional endpoint and overrides, pin its model,
and extend the [generator](codegen.md#update-a-model) for the selected operations.
Add request, response, pagination and retry cases. Leave application ownership, leases, resource
provisioning and reconciliation in consumers. See [source acknowledgements](../THIRD-PARTY-NOTICES.md).

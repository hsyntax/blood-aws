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
    Runtime -->|SigV4| Credentials["aws.CredentialProvider"]
    Credentials --> Default["Environment, SSO, ECS or IMDSv2"]
    Default --> SSO["Generated SSO and OIDC clients"]
    Default --> Metadata["ECS and IMDSv2 clients"]
    SSO --> Bootstrap["Live with NoCredentials"]
    Metadata --> Bootstrap
    Bootstrap --> Attempt
    Credentials --> Cache["aws.runtime.CachedCredentials"]
    Cache --> Roles["aws.roles<br/>AssumeRole or web identity"]
    Roles --> STS["sts.Live on the base transport"]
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

The optional [role sources](credentials.md#refreshing-sts-roles) share the
runtime cache with the same refresh rules as ECS and EC2. Each layer owns a
separate session. The base transport signs AssumeRole using its own provider.
The validated AssumeRoleWithWebIdentity form can use a bootstrap binding
without source credentials. The [role example](../examples/roles/main.blood)
shows both flows.

The default provider binds `Live` with `NoCredentials` for credential exchanges.
Both bindings share the same `Attempt` backend. The bootstrap binding rejects
SigV4, and the application binding rejects metadata. Generated SSO and OIDC
clients use their regional HTTPS endpoints and authenticate with the cached
login. The two metadata clients use typed destinations, fixed link-local
addresses, a three-second timeout and no regional routing. The native backend
enables HTTP and literal IP lookup only within the restricted metadata call.
See [credential selection and refresh](credentials.md).

## Code generation

The [Smithy generator](codegen.md) runs in its own workspace. Selected service
operations become regular Blood types and protocol functions. One generated
`Client` and `Live()` layer per service use the shared `aws.Transport` interface.
The compiler can build consumers from the SDK packages alone.
The [STS, EC2 and S3 decoders](codegen.md#generated-xml-response-decoders) share a
bounded [XML reader](../aws/xmlcodec) with no network, filesystem or FFI
dependencies. Packages that only need the core transport or JSON clients
can omit it.

## Adding a service

To add a service, register its regional endpoint and overrides, pin its model,
and extend the [generator](codegen.md#update-a-model) for the selected operations.
Add request, response, pagination and retry cases. Leave application ownership, leases, resource
provisioning and reconciliation in consumers. See [source acknowledgements](../THIRD-PARTY-NOTICES.md).

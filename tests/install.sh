#!/bin/sh
# Exercise Git package resolution in fresh consumers, including transitive capability grants.
set -eu
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
fixtures="$PWD/tests"
# Boiler collects source files from a Git working tree. Keep each consumer
# independent of the SDK checkout and of the other backends.
init_consumer() {
    git init -q
    printf '%s\n' '.blood/' 'consumer' > .gitignore
}

reject_dependency() {
    if grep -Fq "name: \"$1\"" package.lock; then
        echo "Unexpected dependency $1 in $backend consumer" >&2
        exit 1
    fi
}

tag=""
case ${1-} in
    --v0.2.0)
        # Check the previous release with its original API surface.
        tag=v0.2.0
        ;;
    --release)
        version=$(sed -n 's/.*version: "\([^"]*\)".*/\1/p' aws/core/package.blood)
        if ! printf '%s\n' "$version" | grep -Eq '^[0-9]+[.][0-9]+[.][0-9]+$'; then
            echo "Expected a stable package version" >&2
            exit 1
        fi
        tag="v$version"
        ;;
    "")
        # The temporary file:// dependency only exists on this machine.
        export BOILER_REMOTE=never BLOOD_PKG_ALLOW_LOCAL=1
        version=$(sed -n 's/.*version: "\([^"]*\)".*/\1/p' aws/core/package.blood)
        for manifest in aws/*/package.blood; do
            if ! grep -Fq "version: \"$version\"" "$manifest"; then
                echo "$manifest does not match aws/core $version" >&2
                exit 1
            fi
        done
        mkdir "$root/sdk"
        cp -R aws workspace.blood examples "$root/sdk/"
        git -C "$root/sdk" init -q
        git -C "$root/sdk" add .
        git -C "$root/sdk" -c user.name=fixture -c user.email=fixture@example.invalid commit -qm fixture
        rev=$(git -C "$root/sdk" rev-parse HEAD)
        sdk="url: \"file://$root/sdk\", rev: \"$rev\""
        ;;
    *) echo "Usage: $0 [--v0.2.0|--release]" >&2; exit 2 ;;
esac
if [ -n "$tag" ]; then
    sdk="url: \"https://github.com/hsyntax/blood-aws.git\", tag: \"$tag\""
fi
# Published releases before SSO omit Fs from the runtime and curl edges.
# The checkout can still carry the previous release's version until tagging.
case $tag in
    v0.2.0|v0.3.0) runtime_caps='[.Env, .Clock, .Random, .Scheduler]' ;;
    *) runtime_caps='[.Env, .Clock, .Fs, .Random, .Scheduler]' ;;
esac
for backend in mock curl native; do
    mkdir "$root/$backend"
    (
        cd "$root/$backend"
        init_consumer
        runtime=""
        if [ "$backend" != mock ]; then
            runtime="Dep { name: \"aws.runtime\", source: .Git { $sdk, path: \"aws/runtime\" }, caps: $runtime_caps }"
        fi
        case $backend in
            mock) extra=''; grants='';;
            curl) extra=", caps: $runtime_caps, allow_ffi: true"; grants='';;
            native)
                extra=', caps: [.Env, .Clock, .Fs, .Net, .Process, .Random, .Scheduler]'
                grants='
        Grant { via: ["aws.native", "http"], caps: [.Clock, .Fs, .Net, .Process, .Random, .Scheduler] }
        Grant { via: ["aws.native", "http", "schedule"], caps: [.Clock] }
        Grant { via: ["aws.native", "http", "tls"], caps: [.Fs] }
        Grant { via: ["aws.native", "http", "tls.io"], caps: [.Fs, .Net] }';;
        esac
        control_plane=""
        if [ "${1-}" != --v0.2.0 ]; then
            control_plane=$(cat <<DEPS
        Dep { name: "kms", source: .Git { $sdk, path: "aws/kms" } }
        Dep { name: "secretsmanager", source: .Git { $sdk, path: "aws/secretsmanager" }, caps: [.Random] }
        Dep { name: "ses", source: .Git { $sdk, path: "aws/ses" } }
DEPS
)
        fi
        dynamodb_caps=""
        if [ "$backend" = mock ] && [ "${1-}" != --v0.2.0 ]; then
            dynamodb_caps=', caps: [.Clock, .Random]'
            cp "$fixtures/consumer_tests.blood" .
        fi
        cat >package.blood <<MANIFEST
Package {
    name: "consumer"
    entry: "consumer.main"
    deps: [
        Dep { name: "aws", source: .Git { $sdk, path: "aws/core" } }
        $runtime
        $control_plane
        Dep { name: "lambda", source: .Git { $sdk, path: "aws/lambda" } }
        Dep { name: "s3", source: .Git { $sdk, path: "aws/s3" } }
        Dep { name: "dynamodb", source: .Git { $sdk, path: "aws/dynamodb" }$dynamodb_caps }
        Dep { name: "sts", source: .Git { $sdk, path: "aws/sts" } }
        Dep { name: "ec2", source: .Git { $sdk, path: "aws/ec2" } }
        Dep { name: "aws.$backend", source: .Git { $sdk, path: "aws/$backend" }$extra }
    ]
    grants: [$grants
    ]
}
MANIFEST
        cat >main.blood <<'APP'
namespace consumer

priv fn example() needs { aws.Transport } fails { aws.Error } {
    provide { lambda.Live(), s3.Live(), sts.Live(), dynamodb.Live() } {
        let _ = s3.Client.head_object(s3.HeadObjectInput { bucket: "sample", key: "key" })?
        let _ = s3.Client.list_objects_v2(s3.ListObjectsV2Input { bucket: "sample" })?
        let parts = s3.ListPartsInput { bucket: "sample", key: "key", upload_id: "upload" }
        let page = s3.Client.list_parts(parts)?
        assert parts.next_page(page)?.is_none()
        let _ = sts.Client.get_caller_identity(sts.GetCallerIdentityInput {})?
        let tables: Map<str, dynamodb.KeysAndAttributes> = Map.new()
        let key: Map<str, dynamodb.AttributeValue> = Map.new()
        key.insert("id", .S("sample"))
        let _ = dynamodb.Client.get_item(dynamodb.GetItemInput { table_name: "items", key: key.clone() })?
        let _ = dynamodb.Client.scan(dynamodb.ScanInput { table_name: "items", limit: .Some(1) })?
        tables.insert("items", dynamodb.KeysAndAttributes { keys: [key] })
        let _ = dynamodb.Client.batch_get_item(dynamodb.BatchGetItemInput { request_items: tables })?
        let _ = lambda.Client.list_functions(lambda.ListFunctionsInput {})?
    }
}
APP
        if [ "$backend" = mock ]; then
            cat >>main.blood <<'APP'
pub fn main() fails { aws.Error } {
    provide { aws.mock.Backend([
        aws.mock.text(200, ""),
        aws.mock.text(200, "<ListBucketResult><IsTruncated>false</IsTruncated></ListBucketResult>"),
        aws.mock.text(200, "<ListPartsResult><IsTruncated>false</IsTruncated></ListPartsResult>"),
        aws.mock.text(200, "<GetCallerIdentityResponse><GetCallerIdentityResult><Account>123456789012</Account><Arn>arn</Arn><UserId>id</UserId></GetCallerIdentityResult></GetCallerIdentityResponse>"),
        aws.mock.text(200, "{}"),
        aws.mock.text(200, "{}"),
        aws.mock.text(200, "{}"),
        aws.mock.text(200, r#"{"Functions":[]}"#),
    ]) } { example()? }
}
APP
        else
            raw=""
            if [ "$backend" = curl ]; then raw=", aws.curl.Raw"; fi
            cat >>main.blood <<APP
pub fn main() fails { aws.Error } {
    provide { std.sys.Host$raw } {
        let cfg = aws.runtime.from_env()?
        let env = aws.runtime.capture_credential_env()
        provide { aws.runtime.Settings.Fixed(cfg, env), aws.$backend.Backend } { example()? }
    }
}
APP
        fi
        echo "Installing $backend from $sdk"
        blood pkg lock
        reject_dependency verify
        if [ "${1-}" != --v0.2.0 ]; then reject_dependency aws.roles; fi
        for other in mock curl native; do
            if [ "$other" != "$backend" ]; then reject_dependency "aws.$other"; fi
        done
        if [ "$backend" = mock ]; then reject_dependency aws.runtime; fi
        if [ "$backend" != native ]; then
            reject_dependency http
            reject_dependency tls
            reject_dependency tls.io
        fi
        if [ -f consumer_tests.blood ]; then blood test -k 'installed '; fi
        blood build consumer.main -o consumer
        if [ "$backend" = mock ]; then ./consumer; fi
        if [ "$backend" != curl ]; then
            if ldd ./consumer | grep -q libcurl; then exit 1; fi
        else
            ldd ./consumer | grep libcurl
        fi
    )
done

# The optional role providers postdate v0.2.0. Exercise their composition
# separately so the mock-only installation still excludes aws.runtime.
if [ "${1-}" != --v0.2.0 ]; then
    backend=roles
    mkdir "$root/roles"
    cd "$root/roles"
    init_consumer
    cp "$fixtures/roles_consumer_tests.blood" .
    cat >package.blood <<MANIFEST
Package {
    name: "consumer"
    deps: [
        Dep { name: "aws", source: .Git { $sdk, path: "aws/core" } }
        Dep { name: "sts", source: .Git { $sdk, path: "aws/sts" } }
        Dep { name: "aws.runtime", source: .Git { $sdk, path: "aws/runtime" }, caps: $runtime_caps }
        Dep { name: "aws.roles", source: .Git { $sdk, path: "aws/roles" }, caps: [.Env, .Fs, .Clock, .Random, .Scheduler] }
    ]
}
MANIFEST
    echo "Installing optional role providers"
    blood pkg lock
    for dep in aws.mock aws.curl aws.native http tls tls.io verify; do reject_dependency "$dep"; done
    blood test -k 'installed '
fi

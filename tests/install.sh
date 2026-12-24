#!/bin/sh
# Exercise Git package resolution in fresh consumers, including transitive capability grants.
set -eu
export BLOOD_PKG_ALLOW_LOCAL=1
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
mkdir "$root/sdk"
cp -R aws workspace.blood examples "$root/sdk/"
(
    cd "$root/sdk"
    git init -q
    git add .
    git -c user.name=fixture -c user.email=fixture@example.invalid commit -qm fixture
    git tag v0.1.0
)
for backend in mock curl native; do
    mkdir "$root/$backend"
    (
        cd "$root/$backend"
        runtime=""
        if [ "$backend" != mock ]; then
            runtime="Dep { name: \"aws.runtime\", source: .Git { url: \"file://$root/sdk\", tag: \"v0.1.0\", path: \"aws/runtime\" }, caps: [.Env, .Clock, .Random, .Scheduler] }"
        fi
        case $backend in
            mock) extra=''; grants='';;
            curl) extra=', caps: [.Env, .Clock, .Random, .Scheduler], allow_ffi: true'; grants='';;
            native)
                extra=', caps: [.Env, .Clock, .Fs, .Net, .Process, .Random, .Scheduler]'
                grants='
        Grant { via: ["aws.native", "http"], caps: [.Clock, .Fs, .Net, .Process, .Random, .Scheduler] }
        Grant { via: ["aws.native", "http", "schedule"], caps: [.Clock] }
        Grant { via: ["aws.native", "http", "tls"], caps: [.Fs] }
        Grant { via: ["aws.native", "http", "tls.io"], caps: [.Fs, .Net] }';;
        esac
        cat >package.blood <<MANIFEST
Package {
    name: "consumer"
    entry: "consumer.main"
    deps: [
        Dep { name: "aws", source: .Git { url: "file://$root/sdk", tag: "v0.1.0", path: "aws/core" } }
        $runtime
        Dep { name: "lambda", source: .Git { url: "file://$root/sdk", tag: "v0.1.0", path: "aws/lambda" } }
        Dep { name: "s3", source: .Git { url: "file://$root/sdk", tag: "v0.1.0", path: "aws/s3" } }
        Dep { name: "dynamodb", source: .Git { url: "file://$root/sdk", tag: "v0.1.0", path: "aws/dynamodb" } }
        Dep { name: "sts", source: .Git { url: "file://$root/sdk", tag: "v0.1.0", path: "aws/sts" } }
        Dep { name: "ec2", source: .Git { url: "file://$root/sdk", tag: "v0.1.0", path: "aws/ec2" } }
        Dep { name: "aws.$backend", source: .Git { url: "file://$root/sdk", tag: "v0.1.0", path: "aws/$backend" }$extra }
    ]
    grants: [$grants
    ]
}
MANIFEST
        cat >main.blood <<'APP'
namespace consumer

priv fn example() needs { aws.Transport } fails { aws.Error } {
    provide { lambda.Live(), s3.ExtendedLive(), sts.Live(), dynamodb.BatchLive() } {
        let _ = s3.ExtendedClient.head_object(s3.HeadObjectInput { bucket: "sample", key: "key" })?
        let _ = sts.Client.get_caller_identity(sts.GetCallerIdentityInput {})?
        let tables: Map<str, dynamodb.KeysAndAttributes> = Map.new()
        let key: Map<str, dynamodb.AttributeValue> = Map.new()
        key.insert("id", .S("sample"))
        tables.insert("items", dynamodb.KeysAndAttributes { keys: [key] })
        let _ = dynamodb.BatchClient.batch_get_item(dynamodb.BatchGetItemInput { request_items: tables })?
        let _ = lambda.Client.list_functions(lambda.ListFunctionsInput {})?
    }
}
APP
        if [ "$backend" = mock ]; then
            cat >>main.blood <<'APP'
pub fn main() fails { aws.Error } {
    provide { aws.mock.Backend([
        aws.mock.text(200, ""),
        aws.mock.text(200, "<GetCallerIdentityResponse><GetCallerIdentityResult><Account>123456789012</Account><Arn>arn</Arn><UserId>id</UserId></GetCallerIdentityResult></GetCallerIdentityResponse>"),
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
        echo "Installing $backend"
        blood pkg lock
        if grep -q 'name: "verify"' package.lock; then
            echo "Test dependency verify leaked into $backend consumer" >&2
            exit 1
        fi
        blood build consumer.main -o consumer
        if [ "$backend" = mock ]; then ./consumer; fi
        if [ "$backend" != curl ]; then
            if ldd ./consumer | grep -q libcurl; then exit 1; fi
        else
            ldd ./consumer | grep libcurl
        fi
        if [ "$backend" != native ]; then
            if grep -q 'name: "http"' package.lock; then exit 1; fi
        fi
        if [ "$backend" = mock ]; then
            if grep -q 'name: "aws.runtime"' package.lock; then exit 1; fi
        fi
    )
done

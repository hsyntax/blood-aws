#!/usr/bin/env bash
# Smoke test package resolution from a clean Git consumer. When run by
# tests/verify.sh, the temporary Git repository and the compiler both live on Boiler.
set -euo pipefail
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
unset BLOOD_DB
if [[ ${1:-} == --release ]]; then
    version=$(sed -n 's/.*version: "\([^"]*\)".*/\1/p' sdk/aws/package.blood)
    git tag --points-at HEAD | grep -Fx "v$version"
    url="https://github.com/hsyntax/blood-aws.git"
    source="url: \"$url\", tag: \"v$version\""
    example=sdk/probe/main.blood
else
    if [[ -n ${BLOOD_TEST_COMPILER:-} ]]; then
        export PATH="$(dirname "$BLOOD_TEST_COMPILER"):$PATH"
    elif [[ -x /opt/blood/bin/blood ]]; then
        export PATH="/opt/blood/bin:$PATH"
    fi
    export BLOOD_PKG_ALLOW_LOCAL=1
    git init -q "$work/repo"
    cp -R sdk "$work/repo/"
    cp workspace.blood "$work/repo/workspace.blood"
    git -C "$work/repo" add .
    git -C "$work/repo" -c user.name=fixture -c user.email=fixture@example.invalid commit -qm fixture
    url="file://$work/repo"
    source="url: \"$url\", rev: \"$(git -C "$work/repo" rev-parse HEAD)\""
    example=sdk/probe/main.blood
fi
mkdir "$work/consumer"
cp "$example" "$work/consumer/main.blood"
cd "$work/consumer"
cat >package.blood <<MANIFEST
Package {
    name: "inventory"
    entry: "inventory.main"
    deps: [
        Dep { name: "aws", source: .Git { $source, path: "sdk/aws" }, caps: [.Clock, .Env, .Random] }
        Dep { name: "aws.credentials", source: .Git { $source, path: "sdk/providers" }, caps: [.Clock, .Env, .Random, .Fs, .Scheduler] }
        Dep { name: "aws.curl", source: .Git { $source, path: "sdk/transport" }, caps: [.Clock, .Env, .Random], allow_ffi: true }
        Dep { name: "aws.sts", source: .Git { $source, path: "sdk/aws/sts" }, caps: [.Clock, .Env, .Random] }
        Dep { name: "aws.lambda", source: .Git { $source, path: "sdk/aws/lambda" }, caps: [.Clock, .Env, .Random] }
        Dep { name: "aws.ec2", source: .Git { $source, path: "sdk/aws/ec2" }, caps: [.Clock, .Env, .Random] }
    ]
    grants: [
        Grant { via: ["aws.credentials", "aws.sso"], source: .Git { url: "$url", path: "sdk/aws/sso" }, caps: [.Clock, .Env, .Random] }
        Grant { via: ["aws.credentials", "aws.ssooidc"], source: .Git { url: "$url", path: "sdk/aws/ssooidc" }, caps: [.Clock, .Env, .Random] }
    ]
}
MANIFEST
blood pkg lock
if grep -Eq 'name: "(verify|aws.codegen)"' package.lock; then exit 1; fi
blood build inventory.main -o "$work/probe"

# Exercise the optional role provider from an independent package without
# depending on curl, a filesystem, or real AWS credentials at runtime.
mkdir "$work/roles"
cd "$work/roles"
cat >package.blood <<MANIFEST
Package {
    name: "rolecheck"
    deps: [
        Dep { name: "aws", source: .Git { $source, path: "sdk/aws" }, caps: [.Clock, .Env, .Random] }
        Dep { name: "aws.sts", source: .Git { $source, path: "sdk/aws/sts" }, caps: [.Clock, .Env, .Random] }
        Dep { name: "aws.credentials", source: .Git { $source, path: "sdk/providers" }, caps: [.Clock, .Env, .Random, .Fs, .Scheduler] }
        Dep { name: "aws.roles", source: .Git { $source, path: "sdk/roles" }, caps: [.Clock, .Env, .Random, .Fs, .Scheduler] }
    ]
    grants: [
        Grant { via: ["aws.credentials", "aws.sso"], source: .Git { url: "$url", path: "sdk/aws/sso" }, caps: [.Clock, .Env, .Random] }
        Grant { via: ["aws.credentials", "aws.ssooidc"], source: .Git { url: "$url", path: "sdk/aws/ssooidc" }, caps: [.Clock, .Env, .Random] }
    ]
}
MANIFEST
cat >role_tests.blood <<'BLOOD'
namespace rolecheck

priv layer Exchange: aws.sts.Sts {
    fn assume_role(input: aws.sts.AssumeRoleRequest) -> aws.sts.AssumeRoleResponse fails { aws.Error } {
        assert input.role_session_name == "test"
        aws.sts.AssumeRoleResponse { credentials: .Some(aws.sts.Credentials {
            access_key_id: "TEST", secret_access_key: "example", session_token: "token",
            expiration: std.time.Timestamp { ns: 900_000_000_000 },
        }) }
    }
}

test "resolve a session through the public role and cache layers" {
    let input = aws.sts.AssumeRoleRequest {
        role_arn: "arn:aws:iam::123456789012:role/Test", role_session_name: "test",
    }
    provide { std.sys.Clock.Test, Exchange, aws.roles.AssumeRole(input), aws.credentials.CachedCredentials } {
        assert aws.CredentialsProvider.credentials()?.session_token == "token"
    }
}
BLOOD
blood pkg lock
if grep -Eq 'name: "(verify|aws.codegen|aws.curl)"' package.lock; then exit 1; fi
blood test

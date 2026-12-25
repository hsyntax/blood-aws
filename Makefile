.DEFAULT_GOAL := test
.PHONY: conformance-build conformance-check integration-build generator generate check-generated test parity models properties check build verify interop loopback install-test install-release-test install-beta-test bench

generator:
	mkdir -p target
	cd codegen && blood build codegen.main -o ../target/codegen

generate: generator
	./target/codegen $(SERVICE)

check-generated: generator
	./target/codegen --check
	sh tests/codegen.sh
	cd codegen && blood test && blood check && blood lint *.blood

test: conformance-check
	python3 tests/test_integration.py
	blood test

conformance-check:
	python3 tests/conformance.py
	python3 tests/test_conformance.py

parity:
	blood test -k 'protocol parity'
	blood test -k 'AWS Go SDK v2'

# Blood runs one case per seed for tests with a (seed: u64) parameter.
TRIALS ?= 32
SEED ?= 0

properties:
	blood test -k 'property:' --seeds '$(SEED):$(TRIALS)'
	cd codegen && blood test -k 'property:' --seeds '$(SEED):$(TRIALS)'

models:
	blood test -k 'model:'
	cd codegen && blood test -k 'model:'

check:
	blood check
	blood lint aws/ examples/

build:
	mkdir -p target
	blood build curldemo.main -o target/curl
	blood build nativedemo.main -o target/native
	blood build mockdemo.main -o target/mock

interop:
	python3 aws/interop/regen.py --check

loopback: build
	./target/mock
	python3 tests/loopback.py

install-release-test:
	sh tests/install.sh --release

install-beta-test:
	sh tests/install.sh --beta

bench: build
	python3 tests/loopback.py --bench 500 --rounds 5

install-test:
	sh tests/install.sh

verify: check-generated test check interop loopback install-test

# Build only. No Make target runs the real AWS probes.
integration-build:
	mkdir -p target
	blood build integration_curl.main -o target/integration-curl
	blood build integration_native.main -o target/integration-experimental-native

conformance-build: integration-build
	cd aws/interop && go build -mod=readonly -o ../../target/live-oracle ./cmd/live

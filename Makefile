.DEFAULT_GOAL := test
.PHONY: generator generate check-generated test check build models properties verify audit-generator install-test install-release-test conformance-check conformance-build integration-build interop

generator:
	mkdir -p target
	blood build aws.codegen.main -o target/codegen

generate:
	python3 tools/smithy/generate.py $(SERVICE)

# Build the SDK in a fresh workspace and compare with committed files.
check-generated:
	audit/guizmaii/run.sh sdk/codegen/inventory_tests.blood --show-output

test:
	blood test

check:
	blood check
	blood lint

build: generator
	mkdir -p target
	blood build inventory.main -o target/generated-live

models:
	audit/guizmaii/run.sh -k 'model:'

TRIALS ?= 32
SEED ?= 0
properties:
	audit/guizmaii/run.sh -k 'property:' --seeds '$(SEED):$(TRIALS)'

install-test:
	audit/guizmaii/run.sh sdk/codegen/install_tests.blood

install-release-test:
	bash tests/install-generated.sh --release

conformance-check:
	python3 tests/conformance/conformance.py
	python3 tests/conformance/test_conformance.py
	python3 tests/conformance/test_integration.py

conformance-build:
	python3 tests/conformance/conformance_build.py

integration-build:
	python3 tests/conformance/conformance_build.py --integration-only

interop:
	cd tests/interop && go test -mod=readonly ./cmd/live
	python3 tests/interop/regen.py --check

verify audit-generator:
	audit/guizmaii/run.sh

.DEFAULT_GOAL := test
.PHONY: generator generate check-generated test parity models check build verify interop loopback install-test bench

generator:
	mkdir -p target
	cd codegen && blood build codegen.main -o ../target/codegen

generate: generator
	./target/codegen $(SERVICE)

check-generated: generator
	./target/codegen --check
	sh tests/codegen.sh
	cd codegen && blood test && blood check && blood lint .

test:
	blood test

parity:
	blood test -k 'protocol parity'
	blood test -k 'AWS Go SDK v2'

models:
	blood test -k 'model:'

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

bench: build
	python3 tests/loopback.py --bench 500 --rounds 5

install-test:
	sh tests/install.sh

verify: check-generated test check interop loopback install-test

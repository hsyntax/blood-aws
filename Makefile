.PHONY: test models check build verify interop loopback install-test bench

test:
	blood test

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

verify: test check interop loopback install-test

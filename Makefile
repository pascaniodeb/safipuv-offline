# Makefile para SAFIPUV
#
# Objetivos:
#   make windows   -> construye el .exe para Windows con herramientas reproducibles
#   make test      -> ejecuta go test, go vet y gofmt

.PHONY: windows test

windows:
	./tools/build-windows.sh

test:
	go test ./...
	go vet ./...
	@FMT_OUTPUT=$$(gofmt -l .); \
	if [ -n "$$FMT_OUTPUT" ]; then \
		echo "gofmt encontró problemas de formato:"; \
		echo "$$FMT_OUTPUT"; \
		exit 1; \
	fi
	echo "gofmt: todo limpio"

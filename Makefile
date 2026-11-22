.PHONY: run build test vet e2e e2e-deps infra infra-down docker

run:            ## Jalankan API (butuh `make infra`)
	go run ./cmd/api

build:
	go build -o bin/api ./cmd/api

test:           ## Unit test
	go test ./...

vet:
	go vet ./...

e2e-deps:
	pip install requests pymupdf opencv-contrib-python-headless

e2e:            ## Uji end-to-end terhadap API yang sedang berjalan
	python tests/e2e.py

infra:          ## Postgres, Redis, MinIO
	docker compose up -d

infra-down:
	docker compose down

docker:         ## Infrastruktur + API dalam container
	docker compose --profile app up -d --build

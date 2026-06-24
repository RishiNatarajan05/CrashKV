.PHONY: build test integration experiments plots docker driver clean lint

GO        ?= go
PYTHON    ?= python3
BIN_DIR   ?= bin
DRIVER_BUILD ?= engine-driver/build

build: $(BIN_DIR)/crashkv driver

$(BIN_DIR)/crashkv:
	mkdir -p $(BIN_DIR)
	$(GO) build -o $(BIN_DIR)/crashkv ./orchestrator/cmd/crashkv

driver:
	mkdir -p $(DRIVER_BUILD)
	cd $(DRIVER_BUILD) && cmake .. && cmake --build . -j

test:
	$(GO) test ./orchestrator/...

integration: build
	$(BIN_DIR)/crashkv run --config experiments/integration.yaml --inject process-kill

experiments: build
	$(BIN_DIR)/crashkv run    --config experiments/workload_mix.yaml
	$(BIN_DIR)/crashkv run    --config experiments/crash_frequency.yaml --inject process-kill
	$(BIN_DIR)/crashkv run    --config experiments/value_size.yaml
	$(BIN_DIR)/crashkv sweep  --config experiments/durability_sweep.yaml

plots:
	$(PYTHON) analysis/plot_throughput.py
	$(PYTHON) analysis/plot_recovery.py
	$(PYTHON) analysis/plot_write_amp.py
	$(PYTHON) analysis/summarize.py

docker:
	docker build -f docker/Dockerfile -t crashkv:latest .

lint:
	$(GO) vet ./...

clean:
	rm -rf $(BIN_DIR) $(DRIVER_BUILD)

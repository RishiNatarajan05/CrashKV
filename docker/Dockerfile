# CrashKV reproducible image.
#
# Pins RocksDB and LevelDB to the apt-shipped versions on Debian
# bookworm (RocksDB 7.8.3, LevelDB 1.23). Builds the C++ engine-driver,
# the Go orchestrator, and runs the integration test as a smoke check.
FROM golang:1.22-bookworm AS build

RUN apt-get update && apt-get install -y --no-install-recommends \
        build-essential \
        cmake \
        libgflags-dev \
        libsnappy-dev \
        zlib1g-dev \
        libbz2-dev \
        liblz4-dev \
        libzstd-dev \
        librocksdb-dev \
        libleveldb-dev \
        python3 \
        python3-pip \
        python3-matplotlib \
        python3-pandas \
        python3-yaml \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download

COPY . .

RUN cd engine-driver && mkdir -p build && cd build && cmake .. && cmake --build . -j
RUN go build -o /out/crashkv ./orchestrator/cmd/crashkv
RUN cp engine-driver/build/crashkv_driver /out/crashkv_driver

# Smoke test: integration must pass before image is considered usable.
RUN go test ./orchestrator/...

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
        librocksdb7.8 \
        libleveldb1d \
        libgflags2.2 \
        python3 \
        python3-matplotlib \
        python3-pandas \
        python3-yaml \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /crashkv
COPY --from=build /out/crashkv /usr/local/bin/crashkv
COPY --from=build /out/crashkv_driver /usr/local/bin/crashkv_driver
COPY experiments /crashkv/experiments
COPY analysis /crashkv/analysis
COPY Makefile /crashkv/Makefile

ENTRYPOINT ["crashkv"]

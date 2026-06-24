// CrashKV engine-driver: a thin "victim" process that links RocksDB or
// LevelDB and exposes a line-delimited protocol on stdin/stdout. The Go
// orchestrator drives it, records every issued op, and may SIGKILL it at
// any instant. The driver MUST NOT do its own buffering on stdout: every
// ack is line-flushed so the orchestrator's view of "what was acked
// before crash" matches reality.
//
// Wire protocol (stdin):
//   SEQ PUT KEY HEXVALUE
//   SEQ GET KEY
//   SEQ DELETE KEY
//   SEQ SCAN KEY                 // scans from KEY forward, bounded
//   SEQ SYNC                     // force durability of pending writes
//   0 SCAN_ALL                   // emit full key/value image, then
//                                // "0 SCAN_ALL_END"
//
// Wire protocol (stdout):
//   SEQ ack                      // op completed, not yet durable
//   SEQ ack DURABLE              // op completed AND durable on disk
//
// "DURABLE" is emitted only when the engine guarantees the write survives
// a crash: either the write was issued with sync=true, or a subsequent
// SYNC covered it. This stream is the orchestrator's durability frontier
// ground truth.

#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <iostream>
#include <memory>
#include <sstream>
#include <string>
#include <vector>

#include <rocksdb/db.h>
#include <rocksdb/options.h>
#include <rocksdb/write_batch.h>
#include <leveldb/db.h>
#include <leveldb/options.h>
#include <leveldb/write_batch.h>

namespace {

struct Config {
    std::string engine = "rocksdb";
    std::string data_dir;
    bool wal = true;
    bool sync = false;
    bool manual_wal_flush = false;
};

std::string hex_decode(const std::string& s) {
    if (s == "-") return std::string();
    std::string out;
    out.reserve(s.size() / 2);
    auto nibble = [](char c) -> int {
        if (c >= '0' && c <= '9') return c - '0';
        if (c >= 'a' && c <= 'f') return c - 'a' + 10;
        if (c >= 'A' && c <= 'F') return c - 'A' + 10;
        return -1;
    };
    for (size_t i = 0; i + 1 < s.size(); i += 2) {
        int hi = nibble(s[i]);
        int lo = nibble(s[i + 1]);
        if (hi < 0 || lo < 0) return std::string();
        out.push_back(static_cast<char>((hi << 4) | lo));
    }
    return out;
}

void emit_ack(uint64_t seq, bool durable) {
    if (durable) {
        std::printf("%llu ack DURABLE\n", (unsigned long long)seq);
    } else {
        std::printf("%llu ack\n", (unsigned long long)seq);
    }
    std::fflush(stdout);
}

// ---------- RocksDB engine ----------------------------------------------
class RocksEngine {
public:
    explicit RocksEngine(const Config& cfg) : cfg_(cfg) {
        rocksdb::Options options;
        options.create_if_missing = true;
        options.manual_wal_flush = cfg.manual_wal_flush;
        rocksdb::DB* raw = nullptr;
        auto status = rocksdb::DB::Open(options, cfg.data_dir, &raw);
        if (!status.ok()) {
            std::fprintf(stderr, "rocksdb open: %s\n", status.ToString().c_str());
            std::exit(2);
        }
        db_.reset(raw);
    }

    void put(uint64_t seq, const std::string& key, const std::string& value) {
        rocksdb::WriteOptions wo;
        wo.sync = cfg_.sync;
        wo.disableWAL = !cfg_.wal;
        auto s = db_->Put(wo, key, value);
        if (!s.ok()) {
            std::fprintf(stderr, "put: %s\n", s.ToString().c_str());
        }
        bool durable = cfg_.sync && cfg_.wal;
        emit_ack(seq, durable);
    }

    void del(uint64_t seq, const std::string& key) {
        rocksdb::WriteOptions wo;
        wo.sync = cfg_.sync;
        wo.disableWAL = !cfg_.wal;
        db_->Delete(wo, key);
        bool durable = cfg_.sync && cfg_.wal;
        emit_ack(seq, durable);
    }

    void get(uint64_t seq, const std::string& key) {
        std::string value;
        db_->Get(rocksdb::ReadOptions(), key, &value);
        emit_ack(seq, false);
    }

    void scan(uint64_t seq, const std::string& start) {
        std::unique_ptr<rocksdb::Iterator> it(db_->NewIterator(rocksdb::ReadOptions()));
        int n = 0;
        for (it->Seek(start); it->Valid() && n < 64; it->Next(), ++n) {}
        emit_ack(seq, false);
    }

    void sync(uint64_t seq) {
        if (cfg_.manual_wal_flush) {
            db_->FlushWAL(/*sync=*/true);
        } else {
            rocksdb::FlushOptions fo;
            fo.wait = true;
            db_->Flush(fo);
        }
        emit_ack(seq, cfg_.wal);
    }

    void scan_all() {
        std::unique_ptr<rocksdb::Iterator> it(db_->NewIterator(rocksdb::ReadOptions()));
        for (it->SeekToFirst(); it->Valid(); it->Next()) {
            std::printf("%s %s\n", it->key().ToString().c_str(), it->value().ToString().c_str());
        }
        std::printf("0 SCAN_ALL_END\n");
        std::fflush(stdout);
    }

private:
    Config cfg_;
    std::unique_ptr<rocksdb::DB> db_;
};

// ---------- LevelDB engine ----------------------------------------------
class LevelEngine {
public:
    explicit LevelEngine(const Config& cfg) : cfg_(cfg) {
        leveldb::Options options;
        options.create_if_missing = true;
        leveldb::DB* raw = nullptr;
        auto status = leveldb::DB::Open(options, cfg.data_dir, &raw);
        if (!status.ok()) {
            std::fprintf(stderr, "leveldb open: %s\n", status.ToString().c_str());
            std::exit(2);
        }
        db_.reset(raw);
    }

    void put(uint64_t seq, const std::string& key, const std::string& value) {
        leveldb::WriteOptions wo;
        wo.sync = cfg_.sync;
        db_->Put(wo, key, value);
        emit_ack(seq, cfg_.sync);
    }

    void del(uint64_t seq, const std::string& key) {
        leveldb::WriteOptions wo;
        wo.sync = cfg_.sync;
        db_->Delete(wo, key);
        emit_ack(seq, cfg_.sync);
    }

    void get(uint64_t seq, const std::string& key) {
        std::string value;
        db_->Get(leveldb::ReadOptions(), key, &value);
        emit_ack(seq, false);
    }

    void scan(uint64_t seq, const std::string& start) {
        std::unique_ptr<leveldb::Iterator> it(db_->NewIterator(leveldb::ReadOptions()));
        int n = 0;
        for (it->Seek(start); it->Valid() && n < 64; it->Next(), ++n) {}
        emit_ack(seq, false);
    }

    void sync(uint64_t seq) {
        leveldb::WriteOptions wo;
        wo.sync = true;
        // LevelDB has no public flush; an empty sync write forces fsync.
        leveldb::WriteBatch b;
        db_->Write(wo, &b);
        emit_ack(seq, true);
    }

    void scan_all() {
        std::unique_ptr<leveldb::Iterator> it(db_->NewIterator(leveldb::ReadOptions()));
        for (it->SeekToFirst(); it->Valid(); it->Next()) {
            std::printf("%s %s\n", it->key().ToString().c_str(), it->value().ToString().c_str());
        }
        std::printf("0 SCAN_ALL_END\n");
        std::fflush(stdout);
    }

private:
    Config cfg_;
    std::unique_ptr<leveldb::DB> db_;
};

// ---------- argv parsing ------------------------------------------------
Config parse_args(int argc, char** argv) {
    Config cfg;
    for (int i = 1; i < argc; ++i) {
        std::string a = argv[i];
        auto next = [&]() -> std::string {
            if (i + 1 >= argc) return "";
            return argv[++i];
        };
        if (a == "--engine") cfg.engine = next();
        else if (a == "--data-dir") cfg.data_dir = next();
        else if (a == "--wal") cfg.wal = next() == "1";
        else if (a == "--sync") cfg.sync = next() == "1";
        else if (a == "--manual-wal-flush") cfg.manual_wal_flush = next() == "1";
    }
    if (cfg.data_dir.empty()) {
        std::fprintf(stderr, "--data-dir required\n");
        std::exit(2);
    }
    return cfg;
}

// ---------- dispatch ---------------------------------------------------
template <typename Engine>
void run(Engine& eng) {
    std::string line;
    while (std::getline(std::cin, line)) {
        if (line.empty()) continue;
        std::istringstream iss(line);
        uint64_t seq = 0;
        std::string op;
        if (!(iss >> seq >> op)) continue;
        if (op == "PUT") {
            std::string key, hex;
            iss >> key >> hex;
            eng.put(seq, key, hex_decode(hex));
        } else if (op == "GET") {
            std::string key; iss >> key;
            eng.get(seq, key);
        } else if (op == "DELETE") {
            std::string key; iss >> key;
            eng.del(seq, key);
        } else if (op == "SCAN") {
            std::string key; iss >> key;
            eng.scan(seq, key);
        } else if (op == "SYNC") {
            eng.sync(seq);
        } else if (op == "SCAN_ALL") {
            eng.scan_all();
        }
    }
}

} // namespace

int main(int argc, char** argv) {
    // Unbuffered stdout: every ack must be flushed before we can crash.
    std::setvbuf(stdout, nullptr, _IOLBF, 0);
    Config cfg = parse_args(argc, argv);
    if (cfg.engine == "rocksdb") {
        RocksEngine eng(cfg);
        run(eng);
    } else if (cfg.engine == "leveldb") {
        LevelEngine eng(cfg);
        run(eng);
    } else {
        std::fprintf(stderr, "unknown engine: %s\n", cfg.engine.c_str());
        return 2;
    }
    return 0;
}

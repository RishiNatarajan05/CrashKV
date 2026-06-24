cmake_minimum_required(VERSION 3.16)
project(crashkv_engine_driver CXX)

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)

if(NOT CMAKE_BUILD_TYPE)
    set(CMAKE_BUILD_TYPE Release)
endif()

add_executable(crashkv_driver driver.cc)

find_path(ROCKSDB_INCLUDE_DIR rocksdb/db.h)
find_library(ROCKSDB_LIB rocksdb)
find_path(LEVELDB_INCLUDE_DIR leveldb/db.h)
find_library(LEVELDB_LIB leveldb)

if(NOT ROCKSDB_LIB OR NOT ROCKSDB_INCLUDE_DIR)
    message(FATAL_ERROR "RocksDB not found. Install via brew install rocksdb or apt install librocksdb-dev.")
endif()
if(NOT LEVELDB_LIB OR NOT LEVELDB_INCLUDE_DIR)
    message(FATAL_ERROR "LevelDB not found. Install via brew install leveldb or apt install libleveldb-dev.")
endif()

target_include_directories(crashkv_driver PRIVATE ${ROCKSDB_INCLUDE_DIR} ${LEVELDB_INCLUDE_DIR})
target_link_libraries(crashkv_driver PRIVATE ${ROCKSDB_LIB} ${LEVELDB_LIB} pthread)

install(TARGETS crashkv_driver DESTINATION bin)

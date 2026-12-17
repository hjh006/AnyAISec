#!/usr/bin/env bash
# Local synthetic integration tests. Use only cached images and disposable
# containers. No project database, application credentials or existing volumes.
set -euo pipefail
cd "$(dirname "$0")/../../backend"
if (( $# == 0 )); then
  set -- postgresql mysql mariadb tidb mongodb
fi

container=''
cleanup() {
  if [[ -n "$container" ]]; then
    docker rm -fv "$container" >/dev/null
    container=''
  fi
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

start() {
  port=$1
  shift
  container=$(docker run --pull=never --rm -d --cpus=2 --memory=950m -p "127.0.0.1::$port" "$@")
  host_port=$(docker port "$container" "$port/tcp" | awk -F: 'NR==1 {print $NF}')
  [[ "$host_port" =~ ^[0-9]+$ ]]
}
# PID 1 in the official images first starts a temporary initialization
# server. Wait for the actual server before loading the fixture.
sql() {
  case "$source" in
    postgresql)
      docker exec -i "$container" psql -v ON_ERROR_STOP=1 -U postgres -d recognition_sample ;;
    tidb)
      docker run -i --rm --pull=never --network "container:$container" --entrypoint mysql mysql:8.4 \
        -h127.0.0.1 -P4000 -uroot --default-character-set=utf8mb4 --connect-timeout=2 ;;
    *)
      docker exec -i -e MYSQL_PWD="$admin" "$container" "$source" \
        --protocol=TCP -h127.0.0.1 -uroot --default-character-set=utf8mb4 ;;
  esac
}
mongo() {
  docker exec -i "$container" mongosh --quiet -u sample_admin -p "$admin" --eval "$1"
}
ready() {
  case "$source" in
    mongodb)
      docker exec "$container" grep -q '^mongod$' /proc/1/comm &&
        mongo 'db.runCommand({ping:1})' ;;
    postgresql)
      docker exec "$container" grep -q '^postgres$' /proc/1/comm &&
        sql <<< 'SELECT 1;' ;;
    *) sql <<< 'SELECT 1;' ;;
  esac
}
# The longer number would look valid if truncated at the 256th character.
printf -v clipped '%245s%s' '' '138000000000'
rows="(1,'高血压','高血压','qa-private 13800000000 / 13800000000; DOB=2000-02-29','alice@example.invalid'),
(2,'肺炎','肺炎','other','second@example.invalid'),
(3,'慢性胃炎','慢性胃炎','$clipped','d***o@example.invalid'),
(4,'待补充','待补充','other',''),
(5,NULL,NULL,NULL,NULL)"
for source in "$@"; do
  echo "Testing $source"
  admin=$(openssl rand -hex 16)
  reader=$(openssl rand -hex 16)
  case "$source" in
    postgresql) start 5432 -e POSTGRES_PASSWORD="$admin" -e POSTGRES_DB=recognition_sample postgres:18.6-alpine ;;
    mysql) start 3306 -e MYSQL_ROOT_PASSWORD="$admin" mysql:8.4 --performance-schema=OFF --innodb-buffer-pool-size=48M ;;
    mariadb) start 3306 -e MARIADB_ROOT_PASSWORD="$admin" mariadb:11.8 --performance-schema=OFF --innodb-buffer-pool-size=48M ;;
    tidb) start 4000 -e GOMAXPROCS=2 -e GOMEMLIMIT=580MiB pingcap/tidb:v8.5.7 --store=unistore --path=/tmp/recognition -L error ;;
    mongodb) start 27017 -e MONGO_INITDB_ROOT_USERNAME=sample_admin -e MONGO_INITDB_ROOT_PASSWORD="$admin" mongo:8.0 --wiredTigerCacheSizeGB 0.25 ;;
    *) echo "Expected postgresql, mysql, mariadb, tidb or mongodb" >&2; exit 2 ;;
  esac
  attempts=0
  until ready >/dev/null 2>&1; do
    docker inspect "$container" >/dev/null
    if (( ++attempts >= 60 )); then echo "Startup timed out" >&2; exit 1; fi
    sleep 1
  done
  case "$source" in
    postgresql)
      sql <<SQL
CREATE ROLE sample_reader LOGIN PASSWORD '$reader';
CREATE SCHEMA sample;
CREATE TABLE sample.customers (id integer PRIMARY KEY, x7 text, opaque_copy text, hidden_note text, v9 text);
COMMENT ON COLUMN sample.customers.x7 IS '诊断结果';
INSERT INTO sample.customers VALUES $rows;
GRANT USAGE ON SCHEMA sample TO sample_reader;
GRANT SELECT ON sample.customers TO sample_reader;
SQL
      dsn="postgres://sample_reader:$reader@127.0.0.1:$host_port/recognition_sample?sslmode=disable" ;;
    mongodb)
      mongo "const sample=db.getSiblingDB('recognition_sample')
        sample.customers.insertMany([
          ['高血压','qa-private 13800000000 / 13800000000; DOB=2000-02-29','alice@example.invalid'],
          ['肺炎','other','second@example.invalid'],
          ['慢性胃炎','$clipped','d***o@example.invalid'],
          ['待补充','other',''],[null,null,null]
        ].map(([diagnosis,hidden_note,v9])=>({profile:{diagnosis,opaque_copy:diagnosis,hidden_note,v9}})))
        sample.createUser({user:'sample_reader',pwd:'$reader',roles:[{role:'read',db:'recognition_sample'}]})" >/dev/null
      dsn="mongodb://sample_reader:$reader@127.0.0.1:$host_port/recognition_sample" ;;
    *)
      sql <<SQL
CREATE DATABASE recognition_sample DEFAULT CHARACTER SET utf8mb4;
USE recognition_sample;
CREATE TABLE customers (id int PRIMARY KEY, x7 text COMMENT '诊断结果', opaque_copy text, hidden_note text, v9 text);
INSERT INTO customers VALUES $rows;
CREATE USER 'sample_reader'@'%' IDENTIFIED BY '$reader';
GRANT SELECT ON recognition_sample.* TO 'sample_reader'@'%';
SQL
      dsn="sample_reader:$reader@tcp(127.0.0.1:$host_port)/recognition_sample" ;;
  esac
  SCARLET_RECOGNITION_TEST_SOURCE="$source" SCARLET_RECOGNITION_TEST_DSN="$dsn" \
    go test -count=1 -v -run '^TestDiscoveryRecognitionLive$' ./internal/collector
  cleanup
done

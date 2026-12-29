package store

import (
	"context"
	_ "embed"
	"encoding/hex"
	"errors"

	"github.com/jackc/pgx/v5"
)

//go:embed release_population.sql
var releasePopulationSQL string

// ReleaseDatabase is an ephemeral comparison between release processes. Neither
// value should appear in a saved report. Target changes on restart or failover.
type ReleaseDatabase struct {
	Target     string `json:"target"`
	Population string `json:"population"`
}

// CheckReleaseDatabase deliberately requires exact migration membership in the
// change window. Normal readiness allows a newer schema for rolling upgrades.
// Verify grants, server identity and roster in the same read-only snapshot.
func (s *Store) CheckReleaseDatabase(ctx context.Context, role, nonce string) (ReleaseDatabase, error) {
	var result ReleaseDatabase
	if b, e := hex.DecodeString(nonce); e != nil || len(b) != 32 || hex.EncodeToString(b) != nonce {
		return result, errors.New("release check requires a fresh 32-byte hexadecimal nonce")
	}
	files, e := migrationFiles.ReadDir("migrations")
	if e != nil || len(files) == 0 {
		return result, errors.New("embedded migration manifest unavailable")
	}
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = f.Name()
	}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var exact, primary bool
		// A primary restart between probes invalidates this check. No privileged
		// cluster functions, advisory locks or database mutations are required.
		e := tx.QueryRow(ctx, `SELECT
			(SELECT count(*)=cardinality($1::text[]) AND coalesce(bool_and(version=ANY($1::text[])),false)
			   FROM plume.schema_migrations),
			NOT pg_is_in_recovery() AND NOT current_setting('default_transaction_read_only')::boolean,
			encode(sha256(decode($2::text,'hex') || convert_to(json_build_array(
			  current_database(),d.oid::text,extract(epoch FROM pg_postmaster_start_time()))::text,'UTF8')),'hex')
			FROM pg_catalog.pg_database d WHERE d.datname=current_database()`, names, nonce).Scan(&exact, &primary, &result.Target)
		if e != nil {
			return errors.New("release database identity unavailable")
		}
		if !primary {
			return errors.New("runtime role requires a writable primary")
		}
		if !exact {
			return errors.New("release migration ledger differs from executable")
		}
		if e = checkServiceGrants(ctx, tx, role); e != nil {
			return e
		}
		if e = tx.QueryRow(ctx, releasePopulationSQL, nonce).Scan(&result.Population); e != nil {
			return errors.New("release workspace and membership check unavailable")
		}
		return nil
	})
	if err != nil {
		return ReleaseDatabase{}, err
	}
	return result, nil
}

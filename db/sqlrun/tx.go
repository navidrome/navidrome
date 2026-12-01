package sqlrun

import (
	"context"
	"database/sql"
)

// Beginner starts transactions. *sql.DB and *sql.Conn satisfy it; *sql.Tx does not.
type Beginner interface {
	BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error)
}

// InTx runs f in a transaction: it joins db when db is already one, and otherwise begins one on db
// and commits it only when f succeeds.
func InTx(ctx context.Context, db Runner, f func(tx Runner) error) error {
	b, ok := db.(Beginner)
	if !ok {
		return f(db)
	}
	tx, err := b.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	// Also runs when f panics. After a Commit it is a no-op.
	defer func() { _ = tx.Rollback() }()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Run with: go run ./examples/sales
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	ifrs "github.com/saidey/laravel-go-ifrs"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	conn, err := db.Open(db.Config{URL: "sqlite::memory:"}, sqlite.Driver)
	if err != nil {
		return err
	}
	defer conn.Close()
	ctx := conn.Context(context.Background())
	if _, err := (db.Migrator{DB: conn, Migrations: ifrs.Migrations()}).Migrate(ctx); err != nil {
		return err
	}
	entity, err := ifrs.CreateEntity(ctx, "Example Company", "USD")
	if err != nil {
		return err
	}
	ledger := ifrs.ForEntity(entity.ID)
	if _, err := ledger.OpenPeriod(ctx, "2026-01-01", "2027-01-01"); err != nil {
		return err
	}
	bank, err := ledger.CreateAccount(ctx, "1000", "Bank", ifrs.Bank)
	if err != nil {
		return err
	}
	sales, err := ledger.CreateAccount(ctx, "4000", "Sales", ifrs.OperatingRevenue)
	if err != nil {
		return err
	}
	value, err := ifrs.ParseAmount("100.00")
	if err != nil {
		return err
	}
	if _, err := ledger.Post(ctx, ifrs.Journal{
		Reference: "CS-0001", Date: "2026-12-03", Narration: "Cash sale",
		Lines: []ifrs.Line{{AccountID: bank.ID, Debit: value}, {AccountID: sales.ID, Credit: value}},
	}); err != nil {
		return err
	}
	report, err := ledger.TrialBalance(ctx, "2026-12-03")
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(data))
	return nil
}

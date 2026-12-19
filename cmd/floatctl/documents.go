package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/brendanv/float/internal/documents"
	"github.com/brendanv/float/internal/txlock"
)

func init() {
	register(&Command{
		Group:    "documents",
		Name:     "migrate-uploads",
		Synopsis: "Move legacy uploads/*.csv import files into documents and link them to their transactions",
		Run:      runDocumentsMigrateUploads,
	})
}

func runDocumentsMigrateUploads(args []string) error {
	fset := flag.NewFlagSet("documents migrate-uploads", flag.ExitOnError)
	dryRun := fset.Bool("dry-run", false, "print what would be migrated without writing anything")
	fset.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: floatctl documents migrate-uploads <data-dir> [--dry-run]")
	}
	if len(args) < 1 {
		fset.Usage()
		return fmt.Errorf("missing <data-dir> argument")
	}
	dataDir := args[0]
	if err := fset.Parse(args[1:]); err != nil {
		return err
	}

	client, err := hledgerClient(filepath.Join(dataDir, "main.journal"))
	if err != nil {
		return err
	}
	ctx := context.Background()
	m, err := documents.PlanUploadsMigration(ctx, client, dataDir, time.Now())
	if err != nil {
		return err
	}
	if len(m.Batches) == 0 {
		fmt.Println("nothing to migrate")
		return nil
	}
	if !*dryRun {
		lock := txlock.New(dataDir, client)
		if err := lock.DoWith(ctx, fmt.Sprintf("migrate %d import upload(s) to documents", len(m.Batches)), m.Paths(), func() error {
			return m.Apply(ctx, client)
		}); err != nil {
			return err
		}
	}

	linked := 0
	for _, b := range m.Batches {
		doc := b.DocumentID
		switch {
		case doc == "":
			doc = "(empty file, removed)"
		case b.Reused:
			doc += " (existing)"
		}
		fmt.Printf("%s\t%s\t%d linked\n", b.BatchID, doc, len(b.LinkedFIDs))
		linked += len(b.LinkedFIDs)
	}
	verb := "migrated"
	if *dryRun {
		verb = "would migrate"
	}
	fmt.Printf("%s %d file(s), linking %d transaction(s)\n", verb, len(m.Batches), linked)
	return nil
}

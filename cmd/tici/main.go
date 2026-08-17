// Command tici runs the retired-traction-battery cascade-use and recycling traceability
// service.
//
// It loads a fixed dataset of retired packs, parties and chains of custody, and serves the
// grading, custody, passport and manifest API on the configured port (default 56421).
// There is nothing else to run: this is a backend, and every answer it gives is worked out
// from the numbers it is holding.
//
// When TICI_JOURNAL names a path, the service keeps an append-only audit journal there and
// refuses to serve if the journal's own chain does not hold up. Without it the service
// runs with no journal, which is how the shipped container image runs: the runtime image
// has no writable filesystem, so a deployment that wants a journal has to mount one and
// point TICI_JOURNAL at it.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"tici/internal/audit"
	"tici/internal/httpapi"
	"tici/internal/intake"
	"tici/internal/seed"
	"tici/internal/store"
	"tici/internal/submit"
)

const (
	defaultPort    = "56421"
	shutdownWindow = 10 * time.Second
	// queueCapacity is how many bench readings may wait for analysis.
	queueCapacity = 64
	// submitAttempts is how many times a manifest is offered to the regulator.
	submitAttempts = 3
	// perAttempt is how long one attempt at the regulator may take.
	perAttempt = 2 * time.Second
	// backoff is how long to wait between attempts.
	backoff = 20 * time.Millisecond
)

// stop leaves the process with a code, after making sure the journal is where a reader can
// find it.
//
// The journal has to be closed here rather than left to the deferred call in main: a
// process that leaves through os.Exit runs no deferred calls at all, and the records that
// say why the service stopped are buffered until something closes the journal. Those
// records are the only account anybody will have afterwards, so losing them is the one
// failure this function exists to prevent.
func stop(journal *audit.Journal, code int, format string, args ...any) {
	log.Printf(format, args...)
	if journal != nil {
		if err := journal.Close(); err != nil {
			log.Printf("cannot close the audit journal: %v", err)
		}
	}
	os.Exit(code)
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = defaultPort
	}

	var journal *audit.Journal
	if path := os.Getenv("TICI_JOURNAL"); path != "" {
		opened, err := audit.Open(path)
		if err != nil {
			stop(nil, 1, "cannot open the audit journal at %s: %v", path, err)
		}
		journal = opened
		defer journal.Close()

		// What is already in the journal is checked before anything is added to it.
		existing, checkErr := audit.Verify(path)
		if _, err := journal.Append(audit.Record{
			Kind: audit.KindBoot,
			Note: "replayed " + strconv.Itoa(len(existing)) + " records, port " + port,
		}); err != nil {
			stop(journal, 1, "cannot write the boot record: %v", err)
		}
		if checkErr != nil {
			if _, err := journal.Append(audit.Record{
				Kind: audit.KindSelfCheckFailed,
				Note: checkErr.Error(),
			}); err != nil {
				log.Printf("cannot write the self-check record: %v", err)
			}
			stop(journal, 1, "audit journal self-check failed, refusing to serve: %v", checkErr)
		}
		log.Printf("audit journal at %s holds %d records", path, len(existing))
	} else {
		log.Printf("no TICI_JOURNAL is configured, so this run keeps no audit journal")
	}

	st := store.New(seed.Data())
	queue := intake.NewQueue(queueCapacity)
	submitter := submit.New(seed.NewRegistry(), submitAttempts, perAttempt, backoff)
	server := &http.Server{
		Addr:         ":" + port,
		Handler:      httpapi.New(st, queue, submitter, journal),
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("tici listening on :%s", port)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-errCh:
		_ = server.Close()
		stop(journal, 1, "server error: %v", err)
	case sig := <-sigCh:
		log.Printf("received signal %s, shutting down", sig)
		ctx, cancel := context.WithTimeout(context.Background(), shutdownWindow)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			log.Printf("graceful shutdown failed: %v", err)
		}
	}
}

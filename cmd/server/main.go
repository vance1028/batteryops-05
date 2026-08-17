// Command batteryops runs the energy-storage battery cabin operations service.
//
// It seeds an in-memory fleet of battery cabins and a spare-parts ledger, then
// serves the inspection, work-order, grid-operation and inventory HTTP API on
// the configured port (default 54467). A background loop periodically rechecks
// SLA breaches and retries dispatches that failed to notify a shift leader.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"batteryops/internal/domain"
	"batteryops/internal/httpapi"
	"batteryops/internal/service"
	"batteryops/internal/store"
)

const (
	defaultPort    = "54467"
	shutdownWindow = 10 * time.Second
	slaInterval    = 60 * time.Second
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = defaultPort
	}

	srvStore := store.New(defaultSeed())
	svc := service.New(srvStore, service.SystemClock{}, service.LoggingNotifier{}, service.Config{})

	httpServer := &http.Server{
		Addr:         ":" + port,
		Handler:      httpapi.New(svc),
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	// Background workers: periodic SLA breach detection and failed-dispatch
	// retries. They run until the process is asked to stop.
	workerCtx, stopWorkers := context.WithCancel(context.Background())
	defer stopWorkers()
	go runBackground(workerCtx, svc)

	errCh := make(chan error, 1)
	go func() {
		log.Printf("batteryops listening on :%s", port)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-errCh:
		log.Printf("server error: %v", err)
		stopWorkers()
		_ = httpServer.Close()
		os.Exit(1)
	case sig := <-sigCh:
		log.Printf("received signal %s, shutting down", sig)
		stopWorkers()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownWindow)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			log.Printf("graceful shutdown failed: %v", err)
		}
	}
}

// runBackground runs the SLA and dispatch-retry loops until ctx is cancelled.
func runBackground(ctx context.Context, svc *service.Service) {
	ticker := time.NewTicker(slaInterval)
	defer ticker.Stop()

	// Run once at startup so a freshly launched instance reports promptly.
	svc.CheckSLA()
	svc.RetryFailedDispatches(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			svc.CheckSLA()
			svc.RetryFailedDispatches(ctx)
		}
	}
}

// defaultSeed provisions a small realistic fleet: two stations each with a pair
// of adjacent cabins (so inspector reassignment has a target) and a stocked
// spare-parts ledger.
func defaultSeed() store.Seed {
	return store.Seed{
		Cabins: []domain.BatteryCabin{
			{ID: "cabin-A1", Name: "Station A Cabin 1", StationID: "st-A", AdjacentID: "cabin-A2", State: domain.CabinStateIdle},
			{ID: "cabin-A2", Name: "Station A Cabin 2", StationID: "st-A", AdjacentID: "cabin-A1", State: domain.CabinStateIdle},
			{ID: "cabin-B1", Name: "Station B Cabin 1", StationID: "st-B", AdjacentID: "cabin-B2", State: domain.CabinStateIdle},
			{ID: "cabin-B2", Name: "Station B Cabin 2", StationID: "st-B", AdjacentID: "cabin-B1", State: domain.CabinStateIdle},
		},
		Parts: []domain.SparePart{
			{SKU: "BAT-CELL-100AH", Name: "100Ah Battery Cell", Stock: 40},
			{SKU: "BMS-CTRL-V2", Name: "BMS Controller V2", Stock: 8},
			{SKU: "DC-AC-INV-50K", Name: "50kW DC/AC Inverter", Stock: 3},
			{SKU: "FUSE-DC-200A", Name: "200A DC Fuse", Stock: 25},
		},
	}
}

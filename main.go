// Command hlp-game serves the game: one Go binary holding the simulation,
// the HTTP API and the embedded browser client.
package main

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/awhsnap/hlp-game/internal/server"
	"github.com/awhsnap/hlp-game/web"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	if v, err := strconv.ParseFloat(os.Getenv("HLP_SPEED"), 64); err == nil && v > 0 && v <= 20 {
		server.Speed = v
		log.Printf("development speed x%.1f", v)
	}
	static, err := fs.Sub(web.Files, "static")
	if err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           server.New(static),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("hlp-game listening on :%s", port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

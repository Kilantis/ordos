// Rooms: the people of a small company book meeting rooms; facilities manage
// the rooms.
package main

import (
	"context"
	"embed"
	"io/fs"
	"log"
	"net/http"
	"os"
	"time"

	"rooms/server"
	"rooms/store"

	_ "time/tzdata" // TZ works in a scratch image
)

//go:embed all:web/dist
var dist embed.FS

func main() {
	addr := env("ADDR", ":8080")
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		log.Fatal("DATABASE_URL is required, for example postgres://rooms:secret@localhost:5432/rooms")
	}
	st, err := store.Open(context.Background(), url, time.Now())
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()
	web, err := fs.Sub(dist, "web/dist")
	if err != nil {
		log.Fatal(err)
	}
	version := env("VERSION", "dev")
	srv := &server.Server{Store: st, Web: web, Now: time.Now, Version: version}
	log.Printf("rooms %s listening on %s", version, addr)
	log.Fatal(http.ListenAndServe(addr, srv.Handler()))
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

package main

import (
	"log"

	"tunapi/internal/config"
	"tunapi/internal/server"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config error: %v", err)
	}

	srv, err := server.Build(cfg)
	if err != nil {
		log.Fatalf("server init error: %v", err)
	}

	log.Printf("TunaHub listening on :%s (base domain: %s)", cfg.ListenPort, cfg.BaseDomain)
	if err := srv.ListenAndServe(); err != nil {
		log.Fatalf("server error: %v", err)
	}
}

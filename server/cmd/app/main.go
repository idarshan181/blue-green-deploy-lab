// Command app is one blue or green instance, started by the controller.
package main

import (
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"time"

	"bluegreenlab/internal/app"
	"bluegreenlab/internal/release"
)

func main() {
	// The controller validated the manifest already; parsing again keeps a hand-run container honest.
	rel, err := release.Parse([]byte(os.Getenv("RELEASE_JSON")))
	if err != nil {
		log.Fatalf("RELEASE_JSON: %v", err)
	}
	h := app.New(app.Config{
		Release:     rel,
		InstanceID:  os.Getenv("INSTANCE_ID"),
		Environment: os.Getenv("ENVIRONMENT"),
		Started:     time.Now(),
		Now:         time.Now,
		Sleep:       time.Sleep,
		Rand:        rand.Float64,
		Logger:      app.NewHTTPLogger(os.Getenv("CONTROLLER_URL"), os.Getenv("LOG_TOKEN")),
	})
	log.Fatal(http.ListenAndServe(":8000", h))
}

// Command weird-earth runs the Street View curiosity harness.
//
//	weird-earth [flags]    run one exploration session (and serve the dashboard)
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"time"

	"github.com/kmesiab/weird-earth/internal/captainslog"
	"github.com/kmesiab/weird-earth/internal/dashboard"
	"github.com/kmesiab/weird-earth/internal/events"
	"github.com/kmesiab/weird-earth/internal/geocode"
	"github.com/kmesiab/weird-earth/internal/geoctx"
	"github.com/kmesiab/weird-earth/internal/llm"
	"github.com/kmesiab/weird-earth/internal/loop"
	"github.com/kmesiab/weird-earth/internal/memory"
	"github.com/kmesiab/weird-earth/internal/streetview"
	"github.com/kmesiab/weird-earth/internal/vision"
)

func main() {
	if err := dispatch(); err != nil {
		log.Fatal(err)
	}
}

func dispatch() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return run(ctx, os.Args[1:])
}

func run(ctx context.Context, argv []string) error {
	fl := flag.NewFlagSet("weird-earth", flag.ExitOnError)
	mode := fl.String("mode", "live", "live (requires GOOGLE_MAPS_API_KEY)")
	driver := fl.String("driver", "llm", "llm (model drives)")
	turns := 20
	if v := os.Getenv("WEIRD_TURNS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			turns = n
		}
	}
	var turnPause time.Duration
	if v := os.Getenv("WEIRD_TURN_PAUSE"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			turnPause = d
		}
	}
	seed := fl.String("seed", "", "starting address (random when unset)")
	dbPath := fl.String("db", "/workspace/weird-earth/memory.db", "sqlite-vec memory DB")
	dataDir := fl.String("data", "/workspace/weird-earth", "frames, journal, local log")
	visionModel := fl.String("vision-model", "google/gemini-3.5-flash", "OpenRouter vision model (single structured pass)")
	embedModel := fl.String("embed-model", "openai/text-embedding-3-small", "OpenRouter embedding model")
	embedDim := fl.Int("embed-dim", 1536, "embedding dimension")
	driverModel := fl.String("driver-model", "google/gemini-3.5-flash", "OpenRouter tool-calling model for -driver llm")
	logSink := fl.String("log", "local", "local")
	addr := fl.String("http", ":8099", "dashboard listen address (empty to disable)")
	hold := fl.Duration("hold", 0, "keep the dashboard up this long after the session ends")
	cfg := loop.DefaultConfig()
	fl.Float64Var(&cfg.TurnStep, "turn-step", cfg.TurnStep, "degrees per turn")
	fl.Float64Var(&cfg.PitchStep, "pitch-step", cfg.PitchStep, "degrees per pan")
	fl.Float64Var(&cfg.FOVStep, "fov-step", cfg.FOVStep, "degrees per zoom")
	_ = fl.Parse(argv)
	seedVal := *seed
	if seedVal == "" {
		seedVal = randomSeed()
	}
	log.Printf("starting at %q", seedVal)
	if *logSink != "local" {
		return fmt.Errorf("unknown -log %q", *logSink)
	}
	cfg.JournalPath = filepath.Join(*dataDir, "journal.md")
	cfg.FrameDir = filepath.Join(*dataDir, "frames")

	mapsKey := os.Getenv("GOOGLE_MAPS_API_KEY")
	if mapsKey == "" {
		return errors.New("GOOGLE_MAPS_API_KEY is required (Street View Static API + Map Tiles API + Geocoding API enabled)")
	}
	httpc := &http.Client{Timeout: 20 * time.Second}
	geo := geocode.Fallback{geocode.Google{Key: mapsKey, HTTP: httpc}, geocode.Nominatim{UserAgent: "weird-earth/0.1", HTTP: httpc}}
	sv := streetview.New(mapsKey, httpc)

	var vis loop.Vision = vision.StubPerceiver{}
	var emb loop.Embedder = vision.HashEmbedder{D: *embedDim}
	var or *llm.Client
	if k := os.Getenv("OPENROUTER_API_KEY"); k != "" {
		or = llm.NewOpenRouter(k)
		vis = &vision.LLMPerceiver{C: or, Model: *visionModel}
		emb = vision.LLMEmbedder{C: or, Model: *embedModel, D: *embedDim}
	} else {
		log.Printf("WARNING: OPENROUTER_API_KEY not set: stub vision + hash embeddings")
	}

	mem, err := memory.Open(*dbPath, emb.Name(), emb.Dim())
	if err != nil {
		return err
	}
	defer mem.Close()
	if err := mem.StartSession(seedVal, *mode); err != nil {
		return err
	}

	sink := captainslog.LocalGit{Dir: filepath.Join(*dataDir, "captains-log")}
	log.Printf("captain's log: local git repo %s", sink.Where())

	bus := events.NewBus(500)
	if *addr != "" {
		srv := &http.Server{Addr: *addr, Handler: dashboard.Handler(bus), ReadHeaderTimeout: 5 * time.Second}
		go func() {
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("dashboard: %v", err)
			}
		}()
		defer srv.Close()
		log.Printf("dashboard: http://localhost%s/dashboard", *addr)
	}

	h := &loop.Harness{Cfg: cfg, SV: sv, Geo: geo, Vis: vis, Emb: emb, Ctx: geoctx.New(), Mem: mem, Log: sink, Bus: bus,
		Logf: log.Printf}
	h.Init()
	log.Printf("session %d · mode=%s · vision=%s · embed=%s · sqlite-vec %s", mem.SessionID, *mode, vis.Name(), emb.Name(), mem.VecVersion())
	bus.Publish(events.KindStats, mem.Stats())
	bus.Publish(events.KindHistory, mem.History(200))

	var d loop.Driver
	switch *driver {
	case "llm":
		if or == nil {
			return errors.New("-driver llm needs OPENROUTER_API_KEY")
		}
		// Seed the position first so the digest is about where we start.
		h.Step(ctx, loop.SearchAddress, map[string]string{"query": seedVal})
		d = loop.LLMDriver{C: or, Model: *driverModel, MaxTurns: turns, Images: 2, TurnPause: turnPause}
	default:
		return fmt.Errorf("unknown -driver %q", *driver)
	}
	digest := mem.Digest(35.6595, 139.7005)
	log.Printf("memory digest at session start:\n%s", digest)
	runErr := d.Run(ctx, h, digest)
	if runErr != nil {
		log.Printf("session ended with error: %v", runErr)
	} else {
		log.Printf("session done: %d anchor(s) committed; stats %v", len(h.Anchors), mem.Stats())
	}
	if *hold > 0 && *addr != "" {
		log.Printf("holding dashboard for %s", *hold)
		select {
		case <-time.After(*hold):
		case <-ctx.Done():
		}
	}
	return runErr
}

var seedLocations = []string{
	"Reykjavik, Iceland",
	"Cape Town, South Africa",
	"Marrakech, Morocco",
	"Buenos Aires, Argentina",
	"Queenstown, New Zealand",
	"Vancouver, Canada",
	"Lisbon, Portugal",
	"Ushuaia, Argentina",
	"Nuuk, Greenland",
	"Hobart, Tasmania",
	"Edinburgh, Scotland",
	"Valparaiso, Chile",
	"Kyoto, Japan",
	"Petra, Jordan",
	"Cusco, Peru",
}

func randomSeed() string {
	r := rand.New(rand.NewSource(time.Now().UnixNano()))
	return seedLocations[r.Intn(len(seedLocations))]
}

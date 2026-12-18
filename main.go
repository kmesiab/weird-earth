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
	"strings"
	"time"

	"github.com/kmesiab/weird-earth/internal/dashboard"
	"github.com/kmesiab/weird-earth/internal/events"
	"github.com/kmesiab/weird-earth/internal/geocode"
	"github.com/kmesiab/weird-earth/internal/geoctx"
	"github.com/kmesiab/weird-earth/internal/llm"
	"github.com/kmesiab/weird-earth/internal/loop"
	"github.com/kmesiab/weird-earth/internal/memory"
	"github.com/kmesiab/weird-earth/internal/retryhttp"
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
	dataDir := fl.String("data", "/workspace/weird-earth", "frames and journal")
	visionModel := fl.String("vision-model", "qwen/qwen3.7-flash", "OpenRouter vision model (single structured pass)")
	visionMaxTokens := fl.Int("vision-max-tokens", 4096, "maximum vision response tokens")
	embedModel := fl.String("embed-model", "openai/text-embedding-3-small", "OpenRouter embedding model")
	embedDim := fl.Int("embed-dim", 1536, "embedding dimension")
	driverModel := fl.String("driver-model", "nvidia/nemotron-3.5-super-vl:free", "OpenRouter tool-calling model for -driver llm")
	tier := fl.String("model-tier", os.Getenv("WEIRD_MODEL_TIER"), "model tier: free, cheap, mid, or top (defaults -driver-model/-vision-model; explicit flags win)")
	addr := fl.String("http", ":8099", "dashboard listen address (empty to disable)")
	hold := fl.Duration("hold", 0, "keep the dashboard up this long after the session ends")
	cfg := loop.DefaultConfig()
	fl.Float64Var(&cfg.TurnStep, "turn-step", cfg.TurnStep, "degrees per turn")
	fl.Float64Var(&cfg.PitchStep, "pitch-step", cfg.PitchStep, "degrees per pan")
	fl.Float64Var(&cfg.FOVStep, "fov-step", cfg.FOVStep, "degrees per zoom")
	_ = fl.Parse(argv)
	set := map[string]bool{}
	fl.Visit(func(f *flag.Flag) { set[f.Name] = true })
	var err error
	if *driverModel, *visionModel, err = resolveTier(*tier, *driverModel, *visionModel, set["driver-model"], set["vision-model"]); err != nil {
		return err
	}
	if *tier = strings.ToLower(strings.TrimSpace(*tier)); *tier == "" {
		*tier = "default"
	}
	seedVal := *seed
	if seedVal == "" {
		seedVal = randomSeed()
	}
	log.Printf("starting at %q", seedVal)
	cfg.JournalPath = filepath.Join(*dataDir, "journal.md")
	cfg.FrameDir = filepath.Join(*dataDir, "frames")

	mapsKey := os.Getenv("GOOGLE_MAPS_API_KEY")
	if mapsKey == "" {
		return errors.New("GOOGLE_MAPS_API_KEY is required (Street View Static API + Map Tiles API + Geocoding API enabled)")
	}
	retryTransport := &retryhttp.Transport{HostIntervals: map[string]time.Duration{
		"nominatim.openstreetmap.org": time.Second,
	}}
	httpc := &http.Client{Transport: retryTransport, Timeout: 20 * time.Second}
	geo := geocode.Fallback{geocode.Google{Key: mapsKey, HTTP: httpc}, geocode.Nominatim{UserAgent: "weird-earth/0.1", HTTP: httpc}}
	sv := streetview.New(mapsKey, httpc)

	orKey := os.Getenv("OPENROUTER_API_KEY")
	if orKey == "" {
		return errors.New("OPENROUTER_API_KEY is required (vision, embeddings and the -driver llm model)")
	}
	or := llm.NewOpenRouter(orKey)
	or.HTTP.Transport = retryTransport
	var vis loop.Vision = &vision.LLMPerceiver{C: or, Model: *visionModel, MaxTokens: *visionMaxTokens}
	var emb loop.Embedder = vision.LLMEmbedder{C: or, Model: *embedModel, D: *embedDim}

	mem, err := memory.Open(*dbPath, emb.Name(), emb.Dim())
	if err != nil {
		return err
	}
	defer mem.Close()
	if err := mem.StartSession(seedVal, *mode); err != nil {
		return err
	}

	bus := events.NewBus(500)
	if *addr != "" {
		srv := &http.Server{Addr: *addr, Handler: dashboard.Handler(bus, mem), ReadHeaderTimeout: 5 * time.Second}
		go func() {
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("dashboard: %v", err)
			}
		}()
		defer srv.Close()
		log.Printf("dashboard: http://localhost%s/dashboard", *addr)
	}

	gctx := geoctx.New()
	gctx.HTTP = httpc // share the same smart client for weather/Nominatim fetches
	h := &loop.Harness{Cfg: cfg, SV: sv, Geo: geo, Vis: vis, Emb: emb, Ctx: gctx, Mem: mem, Bus: bus,
		Logf: log.Printf}
	h.Init()
	log.Printf("session %d · mode=%s · tier=%s · driver=%s · vision=%s · embed=%s · sqlite-vec %s", mem.SessionID, *mode, *tier, *driverModel, vis.Name(), emb.Name(), mem.VecVersion())
	bus.Publish(events.KindStats, mem.Stats())
	bus.Publish(events.KindHistory, mem.History(200))

	var d loop.Driver
	var runErr error
	switch *driver {
	case "llm":
		start := h.Step(ctx, loop.SearchAddress, map[string]string{"query": seedVal})
		if h.Cam.Pano == "" {
			runErr = fmt.Errorf("cannot start at %q: %s", seedVal, strings.TrimPrefix(start.Text, "ERROR: "))
		}
		d = loop.LLMDriver{C: or, Model: *driverModel, MaxTurns: turns, Images: 2, TurnPause: turnPause}
	default:
		return fmt.Errorf("unknown -driver %q", *driver)
	}
	if runErr == nil {
		digest := mem.Digest(h.Cam.Lat, h.Cam.Lng)
		log.Printf("memory digest at session start:\n%s", digest)
		runErr = d.Run(ctx, h, digest)
	}
	if runErr != nil {
		log.Printf("session ended with error: %v", runErr)
	} else {
		log.Printf("session done: %d anchor(s) saved to SQLite; stats %+v", h.Anchors, mem.Stats())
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
	"Nathan Road, Tsim Sha Tsui, Hong Kong",
	"Silom Road, Bangkok, Thailand",
	"Shijo-dori, Kyoto, Japan",
	"Jalan Alor, Kuala Lumpur, Malaysia",
	"Colaba Causeway, Mumbai, India",
	"Connaught Place, New Delhi, India",
	"Jalan Thamrin, Jakarta, Indonesia",
	"Ayala Avenue, Makati, Philippines",
	"Thamel Marg, Kathmandu, Nepal",
	"Mall Road, Manali, India",
	"Sheikh Zayed Road, Dubai, UAE",
	"Hamra Street, Beirut, Lebanon",
	"Gran Via, Madrid, Spain",
	"Via del Corso, Rome, Italy",
	"Damrak, Amsterdam, Netherlands",
	"Rua Augusta, Lisbon, Portugal",
	"Nevsky Prospekt, Saint Petersburg, Russia",
	"Avenue Michel Croz, Chamonix, France",
	"Storgata, Tromso, Norway",
	"Kenyatta Avenue, Nairobi, Kenya",
	"Allen Avenue, Ikeja, Lagos, Nigeria",
	"Independence Avenue, Windhoek, Namibia",
	"Swakopmund, Namibia",
	"Robson Street, Vancouver, Canada",
	"Banff Avenue, Banff, Alberta, Canada",
	"Main Street, Moab, UT, USA",
	"King Street, Honolulu, HI, USA",
	"Madero Street, Mexico City, Mexico",
	"Avenida Tulum, Tulum, Mexico",
	"Old San Juan, San Juan, Puerto Rico",
	"Avenida Paulista, Sao Paulo, Brazil",
	"Avenida Atlantica, Copacabana, Rio de Janeiro, Brazil",
	"Paseo Ahumada, Santiago, Chile",
	"Calle de la Ronda, Quito, Ecuador",
	"La Paz, Bolivia",
	"Calle de la Moneda, Cartagena, Colombia",
	"Avenida San Martin, Ushuaia, Argentina",
	"George Street, Sydney, NSW, Australia",
	"Salamanca Place, Hobart, Tasmania",
	"Shotover Street, Queenstown, New Zealand",
	"Mitchell Street, Darwin, Australia",
	"Esplanade, Cairns, Australia",
}

func randomSeed() string {
	r := rand.New(rand.NewSource(time.Now().UnixNano()))
	return seedLocations[r.Intn(len(seedLocations))]
}

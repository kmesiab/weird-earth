// Command weird-earth runs the Street View curiosity harness.
//
//	weird-earth [flags]           run one exploration session (and serve the dashboard)
//	weird-earth publish [flags]   push this module's source to github.com/<user>/<repo>
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/kmesiab/weird-earth/internal/captainslog"
	"github.com/kmesiab/weird-earth/internal/dashboard"
	"github.com/kmesiab/weird-earth/internal/events"
	"github.com/kmesiab/weird-earth/internal/geocode"
	"github.com/kmesiab/weird-earth/internal/geoctx"
	"github.com/kmesiab/weird-earth/internal/llm"
	"github.com/kmesiab/weird-earth/internal/loop"
	"github.com/kmesiab/weird-earth/internal/memory"
	"github.com/kmesiab/weird-earth/internal/mock"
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
	if len(os.Args) > 1 && os.Args[1] == "publish" {
		return publish(ctx, os.Args[2:])
	}
	return run(ctx, os.Args[1:])
}

func githubToken() string {
	for _, k := range []string{"WEIRD_EARTH_GITHUB_TOKEN", "GITHUB_TOKEN", "GH_TOKEN"} {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return ""
}

func run(ctx context.Context, argv []string) error {
	fl := flag.NewFlagSet("weird-earth", flag.ExitOnError)
	mode := fl.String("mode", "auto", "auto | live | mock (mock serves Street View from ./fixtures)")
	driver := fl.String("driver", "script", "script (deterministic demo) | llm (model drives)")
	turns := fl.Int("turns", 20, "max turns for -driver llm")
	seed := fl.String("seed", "Shibuya Scramble Crossing, Tokyo", "starting address")
	dbPath := fl.String("db", "/workspace/weird-earth/memory.db", "sqlite-vec memory DB")
	dataDir := fl.String("data", "/workspace/weird-earth", "frames, journal, local log")
	visionModel := fl.String("vision-model", "google/gemini-3.5-flash", "OpenRouter vision model (single structured pass)")
	embedModel := fl.String("embed-model", "openai/text-embedding-3-small", "OpenRouter embedding model")
	embedDim := fl.Int("embed-dim", 1536, "embedding dimension")
	driverModel := fl.String("driver-model", "google/gemini-3.5-flash", "OpenRouter tool-calling model for -driver llm")
	logSink := fl.String("log", "auto", "auto | github | local")
	ghUser := fl.String("github-user", "kmesiab", "required GitHub login for the captain's log")
	repo := fl.String("repo", "weird-earth", "captain's-log repo name")
	addr := fl.String("http", ":8099", "dashboard listen address (empty to disable)")
	hold := fl.Duration("hold", 0, "keep the dashboard up this long after the session ends")
	cfg := loop.DefaultConfig()
	fl.Float64Var(&cfg.TurnStep, "turn-step", cfg.TurnStep, "degrees per turn")
	fl.Float64Var(&cfg.PitchStep, "pitch-step", cfg.PitchStep, "degrees per pan")
	fl.Float64Var(&cfg.FOVStep, "fov-step", cfg.FOVStep, "degrees per zoom")
	_ = fl.Parse(argv)
	cfg.JournalPath = filepath.Join(*dataDir, "journal.md")
	cfg.FrameDir = filepath.Join(*dataDir, "frames")

	mapsKey := os.Getenv("GOOGLE_MAPS_API_KEY")
	if *mode == "auto" {
		*mode = "mock"
		if mapsKey != "" {
			*mode = "live"
		}
	}
	httpc := &http.Client{Timeout: 20 * time.Second}
	var geo loop.Geocoder
	switch *mode {
	case "live":
		if mapsKey == "" {
			return errors.New("-mode live needs GOOGLE_MAPS_API_KEY (Street View Static API + Map Tiles API + Geocoding API enabled)")
		}
		geo = geocode.Fallback{geocode.Google{Key: mapsKey, HTTP: httpc}, geocode.Nominatim{UserAgent: "weird-earth/0.1", HTTP: httpc}}
	case "mock":
		mapsKey = "MOCK_KEY"
		httpc = &http.Client{Transport: &mock.Transport{PhotoDir: "fixtures/photos"}}
		geo = geocode.Google{Key: mapsKey, HTTP: httpc}
	default:
		return fmt.Errorf("unknown -mode %q", *mode)
	}
	sv := streetview.New(mapsKey, httpc)
	sv.Secret = os.Getenv("GOOGLE_MAPS_SIGNING_SECRET")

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
	if err := mem.StartSession(*seed, *mode); err != nil {
		return err
	}

	var sink captainslog.Logger
	tok := githubToken()
	switch {
	case *logSink == "github" || (*logSink == "auto" && tok != ""):
		if tok == "" {
			return errors.New("-log github needs GITHUB_TOKEN / GH_TOKEN")
		}
		gh := captainslog.NewGitHub(tok, *ghUser, *repo)
		info, err := gh.Ensure(ctx)
		if err != nil {
			return err
		}
		log.Printf("captain's log: %s (private=%v, default=%s, identity verified as %s)", info.HTMLURL, info.Private, info.DefaultBranch, *ghUser)
		sink = gh
	default:
		sink = captainslog.LocalGit{Dir: filepath.Join(*dataDir, "captains-log")}
		log.Printf("captain's log: local git repo %s (no GitHub token)", sink.Where())
	}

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
		h.Step(ctx, loop.SearchAddress, map[string]string{"query": *seed})
		d = loop.LLMDriver{C: or, Model: *driverModel, MaxTurns: *turns, Images: 2}
	case "script":
		d = loop.ScriptedDriver{Steps: demoScript(*seed), Report: report}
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

func report(s loop.ScriptStep, obs loop.Observation) {
	args := ""
	for k, v := range s.Args {
		args += fmt.Sprintf(" %s=%q", k, v)
	}
	text := obs.Text
	if !s.Show {
		text = strings.SplitN(text, "\n", 2)[0]
	}
	fmt.Printf("\n>>> %s%s\n    thought: %s\n%s\n", s.Verb, args, s.Thought, indent(text))
}

func indent(s string) string {
	return "    " + strings.ReplaceAll(strings.TrimRight(s, "\n"), "\n", "\n    ")
}

// publish pushes the module source to the repo in one commit (Git Data API).
func publish(ctx context.Context, argv []string) error {
	fl := flag.NewFlagSet("publish", flag.ExitOnError)
	ghUser := fl.String("github-user", "kmesiab", "required GitHub login")
	repo := fl.String("repo", "weird-earth", "repo name")
	msg := fl.String("m", "weird-earth harness source", "commit message")
	_ = fl.Parse(argv)
	tok := githubToken()
	if tok == "" {
		return errors.New("publish needs GITHUB_TOKEN / GH_TOKEN (repo scope / fine-grained: Administration+Contents write on kmesiab)")
	}
	gh := captainslog.NewGitHub(tok, *ghUser, *repo)
	info, err := gh.Ensure(ctx)
	if err != nil {
		return err
	}
	var files []captainslog.File
	err = filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (strings.HasPrefix(d.Name(), ".") && p != "." && d.Name() != ".github" || d.Name() == "bin") {
			return filepath.SkipDir
		}
		if d.IsDir() || d.Name() == "weird-earth" {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files = append(files, captainslog.File{Path: filepath.ToSlash(p), Content: b})
		return nil
	})
	if err != nil {
		return err
	}
	res, err := gh.CommitFiles(ctx, *msg, files)
	if err != nil {
		return err
	}
	log.Printf("published %d files to %s (private=%v, branch %s): %s", len(files), info.HTMLURL, info.Private, info.DefaultBranch, res.URL)
	return nil
}

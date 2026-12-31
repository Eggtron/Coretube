package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/eggtron/coretube/internal/ai"
	"github.com/eggtron/coretube/internal/engine"
	"github.com/eggtron/coretube/internal/platform"
	"github.com/eggtron/coretube/internal/server"
	"github.com/eggtron/coretube/internal/storage"
	"github.com/eggtron/coretube/internal/store"
	"github.com/eggtron/coretube/internal/worker"
	"github.com/eggtron/coretube/web"
)

var version = "dev" // set by the build

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		c := http.Client{Timeout: 4 * time.Second}
		res, err := c.Get("http://127.0.0.1:" + env("PORT", "8080") + "/healthz")
		if err != nil || res.StatusCode != 200 {
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	data, err := filepath.Abs(env("DATA_DIR", "data"))
	if err != nil {
		return err
	}
	tmp, cache := filepath.Join(data, "tmp"), filepath.Join(data, "cache")
	os.RemoveAll(tmp) // leftovers of interrupted downloads
	for _, d := range []string{tmp, cache} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	st, err := store.Open(data, os.Getenv("CORETUBE_SECRET"))
	if err != nil {
		return err
	}
	defer st.Close()
	files, err := storage.New(filepath.Join(data, "media"), st)
	if err != nil {
		return err
	}
	eng := engine.New(filepath.Join(data, "engines"), env("ENGINES_DIR", "/opt/engines"), cache, st)
	pl := &platform.Service{Engines: eng, St: st, TmpDir: tmp}
	models := &ai.Service{Dir: filepath.Join(data, "ai"), Packages: filepath.Join(env("ENGINES_DIR", "/opt/engines"), "ai")}
	wk := worker.New(st, pl, files, models, data)
	srv := &server.Server{St: st, Fs: files, Pl: pl, Eng: eng, Wk: wk, Web: web.FS(), Version: version, Ctx: ctx,
		PublicURL: strings.TrimSuffix(os.Getenv("PUBLIC_URL"), "/")}
	h, err := srv.Handler()
	if err != nil {
		return err
	}
	if err := wk.Start(ctx); err != nil {
		return err
	}
	go eng.AutoUpdate(ctx)
	log.Printf("Coretube %s on port %s, data in %s", version, env("PORT", "8080"), data)
	err = server.Serve(ctx, ":"+env("PORT", "8080"), h)
	stop()
	wk.Wait()
	return err
}

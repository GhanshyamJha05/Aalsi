package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/aalsi-app/aalsi/demo"
	"github.com/aalsi-app/aalsi/eval"
	"github.com/aalsi-app/aalsi/pkg/extractor"
	"github.com/aalsi-app/aalsi/pkg/server"
	"github.com/aalsi-app/aalsi/pkg/store"
	"github.com/aalsi-app/aalsi/pkg/tracker"
	"github.com/aalsi-app/aalsi/pkg/watcher"
	"github.com/aalsi-app/aalsi/prompts"
)

const version = "1.0.0"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "watch":
			runWatch(os.Args[2:])
			return
		case "purge":
			runPurge()
			return
		case "eval":
			runEval(os.Args[2:])
			return
		case "demo-data":
			runDemoData(os.Args[2:])
			return
		case "version":
			fmt.Printf("Aalsi v%s\n", version)
			return
		case "help", "-h", "--help":
			printUsage()
			return
		}
	}

	runServer()
}

func printUsage() {
	fmt.Printf("Aalsi v%s — Local-First Deadline Catcher\n\n", version)
	fmt.Println("Usage:")
	fmt.Println("  aalsi [--lan] [--port 8080] [--model gemma3:12b] [--ollama-url http://127.0.0.1:11434]")
	fmt.Println("  aalsi watch [--model gemma3:12b] [--ollama-url URL] <inbox-folder> [out-folder]")
	fmt.Println("  aalsi eval [--model gemma3:12b] [--ollama-url URL] [demo-dir]")
	fmt.Println("  aalsi demo-data [out-dir]")
	fmt.Println("  aalsi purge")
	fmt.Println("  aalsi version")
}

func defaultOllamaURL() string {
	if host := os.Getenv("OLLAMA_HOST"); host != "" {
		if len(host) >= 4 && host[:4] == "http" {
			return host
		}
		return "http://" + host
	}
	return "http://127.0.0.1:11434"
}

func loadPromptTemplate() string {
	if promptData, err := os.ReadFile("prompts/extract_v1.txt"); err == nil && len(promptData) > 0 {
		return string(promptData)
	}
	return prompts.ExtractV1
}

func getAppDataDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	dir := filepath.Join(home, ".aalsi")
	_ = os.MkdirAll(dir, 0755)
	return dir
}

func runServer() {
	lanFlag := flag.Bool("lan", false, "Expose server on local area network (LAN)")
	portFlag := flag.Int("port", 8080, "HTTP server port")
	modelFlag := flag.String("model", "gemma3:12b", "Gemma model name (e.g. gemma3:12b, gemma3:4b)")
	ollamaURLFlag := flag.String("ollama-url", defaultOllamaURL(), "Ollama base URL")
	flag.Parse()

	dataDir := getAppDataDir()
	dbPath := filepath.Join(dataDir, "aalsi.db")

	st, err := store.Open(dbPath)
	if err != nil {
		log.Fatalf("Failed to open SQLite database at %s: %v", dbPath, err)
	}
	defer st.Close()

	tr := tracker.New(st)

	ext := extractor.New(extractor.Config{
		BaseURL: *ollamaURLFlag,
		Model:   *modelFlag,
	}, loadPromptTemplate())

	loc := time.FixedZone("IST", 5*3600+30*60)
	srv := server.NewServer(server.Config{
		Store:     st,
		Tracker:   tr,
		Extractor: ext,
		Location:  loc,
		ModelName: *modelFlag,
	})

	bindHost := "127.0.0.1"
	var displayURL string

	if *lanFlag {
		bindHost = "0.0.0.0"
		lanIP, err := server.DetectLANIPv4()
		if err != nil {
			log.Printf("[WARNING] --lan requested, but no active LAN IPv4 detected: %v", err)
			displayURL = fmt.Sprintf("http://127.0.0.1:%d", *portFlag)
		} else {
			displayURL = fmt.Sprintf("http://%s:%d", lanIP, *portFlag)
		}
	} else {
		displayURL = fmt.Sprintf("http://127.0.0.1:%d", *portFlag)
	}

	addr := fmt.Sprintf("%s:%d", bindHost, *portFlag)

	fmt.Println("=============================================================")
	fmt.Printf("💤 Aalsi v%s — Local-First Deadline Catcher\n", version)
	fmt.Printf("👉 Listening on: %s\n", displayURL)
	if *lanFlag {
		fmt.Printf("📱 Mobile access URL: %s\n", displayURL)
	}
	fmt.Printf("💾 Database: %s\n", dbPath)
	fmt.Printf("🤖 Gemma Model: %s (via Ollama)\n", *modelFlag)
	fmt.Println("   'Aalsi did the reading. You do the doing.'")
	fmt.Println("=============================================================")

	httpServer := &http.Server{
		Addr:    addr,
		Handler: srv,
	}

	go func() {
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP server failed: %v", err)
		}
	}()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	<-sigChan

	log.Println("\nShutting down gracefully...")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	httpServer.Shutdown(ctx)
}

func runWatch(args []string) {
	fs := flag.NewFlagSet("watch", flag.ExitOnError)
	modelFlag := fs.String("model", "gemma3:12b", "Gemma model name (e.g. gemma3:12b, gemma3:4b)")
	ollamaURLFlag := fs.String("ollama-url", defaultOllamaURL(), "Ollama base URL")
	_ = fs.Parse(args)

	posArgs := fs.Args()
	if len(posArgs) < 1 {
		fmt.Println("Usage: aalsi watch [--model gemma3:12b] <inbox-folder> [out-folder]")
		os.Exit(1)
	}

	inbox := posArgs[0]
	out := ""
	if len(posArgs) > 1 {
		out = posArgs[1]
	} else {
		home, _ := os.UserHomeDir()
		out = filepath.Join(home, "Aalsi", "out")
	}

	dataDir := getAppDataDir()
	dbPath := filepath.Join(dataDir, "aalsi.db")

	st, err := store.Open(dbPath)
	if err != nil {
		log.Fatalf("Opening db: %v", err)
	}
	defer st.Close()

	tr := tracker.New(st)
	ext := extractor.New(extractor.Config{
		BaseURL: *ollamaURLFlag,
		Model:   *modelFlag,
	}, loadPromptTemplate())

	w := watcher.New(watcher.Config{
		InboxDir:  inbox,
		OutDir:    out,
		Store:     st,
		Tracker:   tr,
		Extractor: ext,
	})

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	if err := w.Start(ctx); err != nil && err != context.Canceled {
		log.Fatalf("Watcher error: %v", err)
	}
}

func runPurge() {
	dataDir := getAppDataDir()
	dbPath := filepath.Join(dataDir, "aalsi.db")

	st, err := store.Open(dbPath)
	if err != nil {
		log.Fatalf("Opening db: %v", err)
	}
	defer st.Close()

	if err := st.PurgeAll(context.Background()); err != nil {
		log.Fatalf("Purge error: %v", err)
	}

	fmt.Println("🧹 All local Aalsi database data successfully purged.")
}

func runDemoData(args []string) {
	outDir := "demo_output"
	if len(args) > 0 {
		outDir = args[0]
	}

	now := time.Now()
	if err := demo.GenerateDemoData(outDir, now); err != nil {
		log.Fatalf("Generating demo data: %v", err)
	}

	fmt.Printf("✅ Synthetic demo data generated in: %s/\n", outDir)
	fmt.Println("   • college_chat_android.txt")
	fmt.Println("   • college_chat_ios.txt")
	fmt.Println("   • ground_truth.json")
}

func runEval(args []string) {
	fs := flag.NewFlagSet("eval", flag.ExitOnError)
	modelFlag := fs.String("model", "gemma3:12b", "Gemma model name (e.g. gemma3:12b, gemma3:4b)")
	ollamaURLFlag := fs.String("ollama-url", defaultOllamaURL(), "Ollama base URL")
	_ = fs.Parse(args)

	demoDir := "demo_output"
	if fs.NArg() > 0 {
		demoDir = fs.Arg(0)
	}

	_ = demo.GenerateDemoData(demoDir, time.Now())

	ext := extractor.New(extractor.Config{
		BaseURL: *ollamaURLFlag,
		Model:   *modelFlag,
	}, loadPromptTemplate())

	h := eval.NewHarness(demoDir)
	fmt.Println("Running Aalsi Evaluation Benchmark Harness...")

	ctx := context.Background()
	if err := h.Run(ctx, ext); err != nil {
		log.Printf("[EVAL] Gemma evaluation skipped: %v", err)
	}

	_ = os.MkdirAll("eval", 0755)
	resultsPath := filepath.Join("eval", "RESULTS.md")
	failuresPath := filepath.Join("eval", "failures.md")

	if err := h.WriteReports(resultsPath, failuresPath); err != nil {
		log.Fatalf("Writing eval reports: %v", err)
	}

	fmt.Printf("✅ Evaluation complete! Results written to %s and %s\n", resultsPath, failuresPath)
}

package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"vietelite_mcp_go/config"
	"vietelite_mcp_go/dashboard"
	"vietelite_mcp_go/db"
	"vietelite_mcp_go/logger"
	"vietelite_mcp_go/middleware"
	"vietelite_mcp_go/tools"
	"vietelite_mcp_go/version"

	"github.com/mark3labs/mcp-go/server"
)

func main() {
	transport := flag.String("transport", "stdio", "Transport mode: stdio or sse")
	host := flag.String("host", "", "Bind address for SSE transport (default: $MCP_HOST or 0.0.0.0)")
	port := flag.Int("port", 0, "HTTP port for SSE transport (default: $MCP_PORT or 8080)")
	showVersion := flag.Bool("version", false, "Print version information and exit")
	checkUpdate := flag.Bool("check-update", false, "Check GitHub for a newer release and exit")
	selfUpdate := flag.Bool("update", false, "Download and install the latest GitHub release, then exit")
	flag.Parse()

	if *showVersion {
		// Version output goes to stdout for `./main --version | ...` pipelines;
		// it runs before any MCP transport is started.
		os.Stdout.WriteString(version.String() + "\n")
		return
	}
	if *checkUpdate {
		os.Exit(runUpdateCheck(os.Stdout))
	}
	if *selfUpdate {
		os.Exit(runUpdate(os.Stdout))
	}

	if err := logger.InitLogger("logs/mcp.log"); err != nil {
		log.Printf("Warning: failed to initialize log file: %v", err)
	}
	logger.Info("SERVER_START", "Initializing VietElite DB MCP Server (%s)...", version.Version)

	// Opt-in self-update before serving requests. Must run after the logger is
	// initialized so failures are recorded, and before stdio takes over stdout.
	autoUpdate()

	cfg := config.LoadConfig()
	if *host == "" {
		*host = cfg.ServerHost
	}
	if *port == 0 {
		*port = cfg.ServerPort
	}

	if err := db.InitPools(cfg); err != nil {
		logger.Error("DB_INIT", "Failed to initialize database pools: %v", err)
		log.Fatalf("Failed to initialize database pools: %v", err)
	}
	logger.Info("DB_INIT", "Successfully connected to MySQL database pools")

	s := server.NewMCPServer(
		"VietElite DB MCP Server",
		version.Version,
		server.WithToolCapabilities(true),
		server.WithResourceCapabilities(false, true),
	)

	tools.RegisterGenericTools(s)
	tools.RegisterBusinessTools(s)
	tools.RegisterResources(s)

	// Initialize capability gap store (non-fatal if fails)
	if err := db.InitGapStore(); err != nil {
		logger.Error("GAP_INIT", "Failed to initialize gap store: %v", err)
		log.Printf("Warning: gap store initialization failed: %v", err)
	} else {
		logger.Info("GAP_INIT", "Capability gap tracking initialized")
	}

	// Initialize API key store (non-fatal if fails)
	if err := db.InitAPIKeyStore(); err != nil {
		logger.Error("APIKEY_INIT", "Failed to initialize API key store: %v", err)
		log.Printf("Warning: API key store initialization failed: %v", err)
	} else {
		logger.Info("APIKEY_INIT", "API key store initialized")
	}

	if *transport == "sse" {
		initialExe, _ := os.Executable()
		sseServer := server.NewSSEServer(s, server.WithSSEDisableLocalhostProtection(true))

		authHandler := middleware.AuthMiddlewareWithKeys(
			cfg.AuthToken,
			db.ValidateAPIKey,
			db.HasActiveAPIKeys,
		)(stripModernHeaderOnSSE(sseServer))

		mux := http.NewServeMux()
		mux.Handle("/sse", authHandler)
		mux.Handle("/message", authHandler)

		addr := net.JoinHostPort(*host, strconv.Itoa(*port))
		httpSrv := &http.Server{
			Addr:    addr,
			Handler: mux,
		}

		dash := dashboard.New(cfg, time.Now(), "logs/mcp.log")
		dash.SetRestartFunc(func() {
			logger.Info("SERVER_RESTART", "Shutting down HTTP server for in-place binary restart...")
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = httpSrv.Shutdown(ctx)
			cancel()
			if err := reexecSelf(initialExe); err != nil {
				logger.Error("SERVER_RESTART", "Failed to re-exec: %v", err)
				log.Printf("Failed to re-exec: %v", err)
			}
		})
		dash.RegisterRoutes(mux)

		if cfg.AuthToken != "" {
			logger.Info("SERVER_READY", "MCP SSE Server with auth protection listening on http://%s/sse...", addr)
			log.Printf("MCP SSE Server with auth protection listening on http://%s/sse", addr)
		} else {
			logger.Info("SERVER_READY", "MCP SSE Server listening on http://%s/sse...", addr)
			log.Printf("MCP SSE Server listening on http://%s/sse", addr)
		}

		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("SERVER_ERROR", "SSE Server error: %v", err)
			log.Fatalf("SSE Server error: %v", err)
		}
		// Give the background restart goroutine time to call syscall.Exec if triggered.
		time.Sleep(5 * time.Second)
	} else {
		logger.Info("SERVER_READY", "MCP Server listening on stdio transport...")
		if err := server.ServeStdio(s); err != nil {
			logger.Error("SERVER_ERROR", "Server runtime error: %v", err)
			log.Fatalf("Server error: %v", err)
		}
	}
}

// stripModernHeaderOnSSE works around an mcp-go v1.1.1 quirk where SSEServer
// forwards Mcp-Protocol-Version into validateStandardHeadersForMessage, causing
// clients (like Claude) that send Mcp-Protocol-Version without Mcp-Method on
// SSE POST /message requests to fail with "header mismatch: Mcp-Method".
func stripModernHeaderOnSSE(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Mcp-Method") == "" {
			r.Header.Del("Mcp-Protocol-Version")
		}
		next.ServeHTTP(w, r)
	})
}

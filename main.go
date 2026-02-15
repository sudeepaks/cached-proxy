package main

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	cacheDir     = ".cache"
	cacheHitMsg  = "Cache HIT"
	cacheMissMsg = "CAche MISS - forwarding to origin"
)

type CachedResponse struct {
	StatusCode int                 `json:"status_code"`
	Headers    map[string][]string `json:"headers"`
	Body       string              `json:"body"`
	Timestamp  int64               `json:"timestamp"`
}

type ProxyServer struct {
	origin string
	client *http.Client
}

type Cache struct {
	directory string
}


func main() {
	
	port := flag.Int("port", 0, "Port number for the proxy server")
	origin := flag.String("origin", "", "Origin server URL")
	clearCache := flag.Bool("clear-cache", false, "Clear the cache")

	flag.Parse()

	// Handle clear-cache command

	if *clearCache {
		cache := NewCache(cacheDir)
		if err := cache.Clear(); err != nil {
			log.Fatalf("Error clearing cache: %v", err)
		}

		fmt.Println("Cache cleared successfully.")
		return
	}


	//validating required flags

	if *port == 0 || *origin == "" {
		printUsage()
		os.Exit(1)
	}


	//validate origin URL
	if _, err := url.Parse(*origin); err != nil {
		log.Fatal("Invalid origin URL: %v", err)
	}

	// create and start proxy server
	proxy := NewProxyServer(*origin)
	startServer(proxy, *port)

}

// NewProxyServer creates a new ProxyServer instance 
func NewProxyServer(origin string) *ProxyServer {
	return &ProxyServer{
		origin: strings.TrimSuffix(origin, "/"),
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// NewCache creates a new Cache instance

func NewCache(directory string) *Cache {
	return &Cache{
		directory: directory,
	}
}

// HandleRequest handles incoming HTTP requests
func (p *ProxyServer) HandleRequest(w http.ResponseWriter,  r *http.Request) {
	log.Printf("%s %s", r.Method, r.URL.Path)

	cache := NewCache(cacheDir)
	cacheKey := generateCacheKey(r.Method, r.URL.String())


	// Try to get cached  response
	if cached, err := cache.Get(cacheKey); err == nil {
		log.Println(cacheHitMsg)
		p.sendCachedResponse(w, cached)
		return
	}

	// Cache miss - forward to origin
	log.Println(cacheMissMsg)
	p.forwardToOrigin(w, r, cache, cacheKey)
}

// forwardToOrigin forwards the request to the origin server

func (p *ProxyServer) forwardToOrigin(w http.ResponseWriter, r *http.Request, cache *Cache, cacheKey string) {
	// Build origin URL

	originURL := p.origin + r.URL.String()

	req, err := http.NewRequest(r.Method, originURL, r.Body)
	if err != nil {
		http.Error(w, "Error creating request", http.StatusInternalServerError)
		log.Printf("Error creating request: %v", err)
		return
	}

	//  Copy headers from original request
	copyHeaders(req.Header, r.Header)

	// Make request to origin
	resp, err := p.client.Do(req)
	if err != nil {
		http.Error(w, "Error forwarding request", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	// Read response body

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		http.Error(w, "Error reading response", http.StatusInternalServerError)
		log.Printf("Error reading response : %v", err)
		return
	}

	// Create cached response
	cached := &CachedResponse{
		StatusCode: resp.StatusCode,
		Headers: resp.Header,
		Body: string(body),
		Timestamp: time.Now().Unix(),
	}

	// Save to cache
	if err := cache.Set(cacheKey, cached); err != nil {
		log.Printf("warning: Failed to cached response: %v", err)
	}

	// Send response to client
	copyHeaders(w.Header(), resp.Header)
	w.Header().Set("X-Cache", "MISS")
	w.WriteHeader(resp.StatusCode)
	w.Write(body)

}

// sendCachedResponse send a cached response to the client
func (p *ProxyServer) sendCachedResponse(w http.ResponseWriter, cached *CachedResponse) {
	copyHeaders(w.Header(), cached.Headers)
	w.Header().Set("X-Cache", "HIT")
	w.WriteHeader(cached.StatusCode)
	w.Write([]byte(cached.Body))
}

// Get retrieves a cached response
func (c *Cache) Get(key string) (*CachedResponse, error) {
	CachePath := filepath.Join(c.directory, key)

	data, err := os.ReadFile(CachePath)
	if err != nil {
		return nil, err
	}

	var cached CachedResponse
	if err := json.Unmarshal(data, &cached); err != nil {
		return nil, err
	}

	return &cached, nil
}

// Set saves a response to cache

func (c *Cache) Set(key string, response *CachedResponse) error {
	// Create cache directory if it doesn't exit
	if err := os.MkdirAll(c.directory, 0755); err != nil {
		return fmt.Errorf("failed to create cache directory: %w", err)
	}

	cachePath := filepath.Join(c.directory, key)
	data, err := json.MarshalIndent(response, "", "  ")

	if err != nil {
		return fmt.Errorf("failed to marshal response: %w", err)
	}

	if err := os.WriteFile(cachePath, data, 0644); err != nil {
		return fmt.Errorf("failed to write cache file: %w", err)
	}
	return nil
}

// Clear remove all cached responses
func (c *Cache) Clear() error {
	if _, err := os.Stat(c.directory); os.IsNotExist(err) {
		fmt.Println("Cache is already empty.")
		return nil
	}

	if err := os.RemoveAll(c.directory); err != nil {
		return fmt.Errorf("failed to remove cache directory : %w", err)
	}

	return nil
}

func generateCacheKey(method, urlPath string) string {
	key := method + ":" + urlPath
	hash := md5.Sum([]byte(key))
	return hex.EncodeToString(hash[:])
}

// generateCachedKey generates a cache key from method and URL
func copyHeaders(dst, src http.Header) {
	for key, values := range src {
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

// startServer starts the HTTP server
func startServer(proxy *ProxyServer, port int){
	http.HandleFunc("/", proxy.HandleRequest)

	addr := fmt.Sprintf(":%d", port)
	fmt.Printf("Cached proxy server running on http://localhost%s\n", addr)
	fmt.Printf("Forwarding request to %s\n", proxy.origin)

	if err := http.ListenAndServe(addr, nil); err != nil {
		log.Fatal("Server failed to start: %v", err)
	}
}

// printUsage prints usage information
func printUsage() {
	fmt.Println("Usage:")
	fmt.Println("  caching-proxy --port <number> --origin <url>")
	fmt.Println("  caching-proxy --clear-cache")
	fmt.Println()
	fmt.Println("Examples:")
	fmt.Println(" caching-proxy --port 3000 --origin http://dummyjson.com")
	fmt.Println(" caching-prooxy --clear-cache")
}
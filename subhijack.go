package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/spf13/pflag"
	"github.com/rix4uni/subhijack/banner"
)

// Fingerprint represents a single fingerprint entry from fingerprints.json
type Fingerprint struct {
	Service        string   `json:"service"`
	Severity       string   `json:"severity"`
	Fingerprint    []string `json:"fingerprint"`
	MatchCondition string   `json:"matchcondition"`
}

// getDefaultFingerprintsPath returns the default path for fingerprints.json
func getDefaultFingerprintsPath() (string, error) {
	usr, err := user.Current()
	if err != nil {
		return "", fmt.Errorf("failed to get current user: %w", err)
	}
	return filepath.Join(usr.HomeDir, ".config", "subhijack", "fingerprints.json"), nil
}

// ensureConfigDirectory creates ~/.config/subhijack/ directory if it doesn't exist
func ensureConfigDirectory(verbose bool) error {
	usr, err := user.Current()
	if err != nil {
		return fmt.Errorf("failed to get current user: %w", err)
	}
	configDir := filepath.Join(usr.HomeDir, ".config", "subhijack")

	if err := os.MkdirAll(configDir, 0755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	if verbose {
		fmt.Fprintf(os.Stderr, "[*] Config directory: %s\n", configDir)
	}

	return nil
}

// downloadFingerprints downloads fingerprints.json from GitHub
func downloadFingerprints(url, destPath string, verbose bool) error {
	if verbose {
		fmt.Fprintf(os.Stderr, "[*] Downloading fingerprints.json from %s\n", url)
	}

	client := &http.Client{
		Timeout: 30 * time.Second,
	}

	resp, err := client.Get(url)
	if err != nil {
		return fmt.Errorf("failed to download fingerprints: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to download fingerprints: HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read downloaded file: %w", err)
	}

	// Validate JSON before writing
	var fingerprints []Fingerprint
	if err := json.Unmarshal(body, &fingerprints); err != nil {
		return fmt.Errorf("downloaded file is not valid JSON: %w", err)
	}

	if err := os.WriteFile(destPath, body, 0644); err != nil {
		return fmt.Errorf("failed to write fingerprints file: %w", err)
	}

	if verbose {
		fmt.Fprintf(os.Stderr, "[*] Saved fingerprints.json to %s\n", destPath)
	}

	return nil
}

// getFingerprintsPath determines the path to fingerprints.json based on flags
func getFingerprintsPath(customPath string, verbose bool) (string, error) {
	if customPath != "" {
		// Use custom path if provided
		return customPath, nil
	}

	// Use default path
	defaultPath, err := getDefaultFingerprintsPath()
	if err != nil {
		return "", err
	}

	// Check if file exists
	if _, err := os.Stat(defaultPath); os.IsNotExist(err) {
		// File doesn't exist, create directory and download
		if err := ensureConfigDirectory(verbose); err != nil {
			return "", err
		}

		githubURL := "https://raw.githubusercontent.com/rix4uni/subhijack/refs/heads/main/fingerprints.json"
		if err := downloadFingerprints(githubURL, defaultPath, verbose); err != nil {
			return "", err
		}
	}

	return defaultPath, nil
}

// loadFingerprints loads and parses the fingerprints.json file
func loadFingerprints(filename string) ([]Fingerprint, error) {
	data, err := os.ReadFile(filename)
	if err != nil {
		return nil, fmt.Errorf("failed to read fingerprints file: %w", err)
	}

	var fingerprints []Fingerprint
	if err := json.Unmarshal(data, &fingerprints); err != nil {
		return nil, fmt.Errorf("failed to parse fingerprints JSON: %w", err)
	}

	return fingerprints, nil
}

// parseServiceList parses comma-separated service names (case-sensitive)
func parseServiceList(serviceList string) map[string]bool {
	result := make(map[string]bool)
	if serviceList == "" {
		return result
	}

	services := strings.Split(serviceList, ",")
	for _, service := range services {
		service = strings.TrimSpace(service)
		if service != "" {
			result[service] = true
		}
	}

	return result
}

// filterFingerprints filters fingerprints based on exclude or onlycheck flags
func filterFingerprints(allFingerprints []Fingerprint, excludeServicesStr, onlyCheckServicesStr string, verbose bool) []Fingerprint {
	var filtered []Fingerprint

	if excludeServicesStr != "" {
		// Exclude mode: filter out matching services
		excludeServices := parseServiceList(excludeServicesStr)

		for _, fp := range allFingerprints {
			if !excludeServices[fp.Service] {
				filtered = append(filtered, fp)
			}
		}

		if verbose {
			var excluded []string
			for service := range excludeServices {
				excluded = append(excluded, service)
			}
			fmt.Fprintf(os.Stderr, "[*] Excluded services: %s\n", strings.Join(excluded, ", "))
		}
	} else if onlyCheckServicesStr != "" {
		// Only check mode: only include matching services
		onlyCheckServices := parseServiceList(onlyCheckServicesStr)

		for _, fp := range allFingerprints {
			if onlyCheckServices[fp.Service] {
				filtered = append(filtered, fp)
			}
		}

		if verbose {
			var checked []string
			for service := range onlyCheckServices {
				checked = append(checked, service)
			}
			fmt.Fprintf(os.Stderr, "[*] Only checking services: %s\n", strings.Join(checked, ", "))
		}
	} else {
		// No filtering
		filtered = allFingerprints
	}

	return filtered
}

// normalizeURL returns the URL as-is if it already has a protocol, otherwise returns empty string
// This allows us to try both https and http protocols
func normalizeURL(url string) string {
	url = strings.TrimSpace(url)
	if url == "" {
		return url
	}
	// If URL already has a protocol, return it as-is
	if strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://") {
		return url
	}
	// Return without protocol - caller will try both
	return url
}

// fetchURLWithFallback tries https:// first, then http:// if https fails
// Returns response body and the URL that worked (or error if both fail)
func fetchURLWithFallback(domain string, timeout time.Duration, userAgent string) (string, string, error) {
	// If domain already has protocol, use it directly
	if strings.HasPrefix(domain, "http://") || strings.HasPrefix(domain, "https://") {
		body, err := fetchURL(domain, timeout, userAgent)
		return body, domain, err
	}

	// Try https:// first
	httpsURL := "https://" + domain
	body, err := fetchURL(httpsURL, timeout, userAgent)
	if err == nil {
		return body, httpsURL, nil
	}

	// Fallback to http://
	httpURL := "http://" + domain
	body, err = fetchURL(httpURL, timeout, userAgent)
	if err == nil {
		return body, httpURL, nil
	}

	// Both failed
	return "", "", fmt.Errorf("both https and http failed for %s", domain)
}

// fetchURL sends an HTTP GET request with custom User-Agent and returns the response body
func fetchURL(url string, timeout time.Duration, userAgent string) (string, error) {
	client := &http.Client{
		Timeout: timeout,
	}

	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("User-Agent", userAgent)

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to fetch URL: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("failed to read response body: %w", err)
	}

	return string(body), nil
}

// checkFingerprint matches the response body against a fingerprint entry
// Returns matched fingerprint strings and whether there was a match
func checkFingerprint(fp Fingerprint, responseBody string) ([]string, bool) {
	var matched []string

	if fp.MatchCondition == "ANY" {
		// Check if any fingerprint string is found
		for _, pattern := range fp.Fingerprint {
			if strings.Contains(responseBody, pattern) {
				matched = append(matched, pattern)
			}
		}
		return matched, len(matched) > 0
	} else if fp.MatchCondition == "ALL" {
		// Check if all fingerprint strings are found
		for _, pattern := range fp.Fingerprint {
			if strings.Contains(responseBody, pattern) {
				matched = append(matched, pattern)
			}
		}
		return matched, len(matched) == len(fp.Fingerprint)
	}

	return nil, false
}

// ANSI color codes
const (
	colorReset       = "\033[0m"
	colorGreen       = "\033[32m"       // Regular green (fallback)
	colorBrightGreen = "\033[92m"       // Bright green for service
	colorCyan        = "\033[36m"       // Cyan for fingerprint
	colorBrightCyan  = "\033[96m"       // Bright cyan for fingerprint
	colorOrange      = "\033[38;5;208m" // Vibrant orange (256-color mode)
	colorOrangeAlt   = "\033[93m"       // Bright yellow/orange fallback for compatibility
)

// Result represents a match result for JSON output
type Result struct {
	Service     string   `json:"service"`
	Severity    string   `json:"severity"`
	URL         string   `json:"url"`
	Fingerprint []string `json:"fingerprint"`
}

// formatOutput formats the match result according to the specified format
// If noColor is true, output will be plain text without ANSI codes
func formatOutput(service, severity, url string, matchedFingerprints []string, noColor bool) {
	if len(matchedFingerprints) == 0 {
		return
	}

	fingerprintStr := strings.Join(matchedFingerprints, ", ")

	if noColor {
		// Plain output without colors
		fmt.Printf("[%s] [%s] %s [%s]\n", service, severity, url, fingerprintStr)
	} else {
		// Colored output: service in bright green, severity in vibrant orange, fingerprint in bright cyan
		fmt.Printf("[%s%s%s] [%s%s%s] %s [%s%s%s]\n",
			colorBrightGreen, service, colorReset,
			colorOrange, severity, colorReset,
			url,
			colorBrightCyan, fingerprintStr, colorReset)
	}
}

func main() {
	// Parse command-line flags
	timeout := pflag.Int("timeout", 30, "Timeout in seconds for HTTP requests")
	userAgent := pflag.StringP("User-Agent", "H", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/127.0.0.0 Safari/537.36", "Custom User-Agent header for HTTP requests")
	concurrency := pflag.Int("concurrency", 50, "Number of concurrent subdomains check")
	jsonOutput := pflag.Bool("json", false, "Output results in JSON format")
	outputFile := pflag.String("output", "", "Save unique output results to a file")
	fingerprintsPath := pflag.String("fingerprints", "", "Custom path to fingerprints.json file")
	excludeServices := pflag.String("es", "", "Exclude services (case-sensitive, comma-separated)")
	onlyCheckServices := pflag.String("onlycheck", "", "Only check specific services (case-sensitive, comma-separated)")
	noColor := pflag.Bool("nc", false, "Disable colored output")
	silent := pflag.Bool("silent", false, "Silent mode.")
	version := pflag.Bool("version", false, "Print the version of the tool and exit.")
	verbose := pflag.Bool("verbose", false, "Show verbose information")
	pflag.Parse()

	// Print version and exit if -version flag is provided
	if *version {
		banner.PrintBanner()
		banner.PrintVersion()
		return
	}

	// Don't Print banner if -silnet flag is provided
	if !*silent {
		banner.PrintBanner()
	}

	// Validate that --es and --onlycheck cannot be used together
	if *excludeServices != "" && *onlyCheckServices != "" {
		fmt.Fprintf(os.Stderr, "Error: --es and --onlycheck cannot be used together\n")
		os.Exit(1)
	}

	// Determine fingerprints.json path
	fpPath, err := getFingerprintsPath(*fingerprintsPath, *verbose)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error determining fingerprints path: %v\n", err)
		os.Exit(1)
	}

	// Load fingerprints
	allFingerprints, err := loadFingerprints(fpPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error loading fingerprints: %v\n", err)
		os.Exit(1)
	}

	// Filter fingerprints based on --es or --onlycheck flags
	fingerprints := filterFingerprints(allFingerprints, *excludeServices, *onlyCheckServices, *verbose)
	if len(fingerprints) == 0 {
		fmt.Fprintf(os.Stderr, "Error: No fingerprints to check after filtering\n")
		os.Exit(1)
	}

	// Read all URLs from stdin
	var urls []string
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		url := normalizeURL(scanner.Text())
		if url != "" {
			urls = append(urls, url)
		}
	}

	if err := scanner.Err(); err != nil {
		fmt.Fprintf(os.Stderr, "Error reading from stdin: %v\n", err)
		os.Exit(1)
	}

	if len(urls) == 0 {
		return
	}

	// Set up worker pool
	urlChan := make(chan string, *concurrency)
	resultChan := make(chan Result, *concurrency)
	var wg sync.WaitGroup
	var collectorWg sync.WaitGroup
	var results []Result
	var resultsMutex sync.Mutex
	var uniqueResults map[string]Result // key: URL+Service for deduplication
	var outputFileHandle *os.File
	var outputWriter *bufio.Writer

	// Open output file if specified
	if *outputFile != "" {
		var err error
		outputFileHandle, err = os.Create(*outputFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error creating output file: %v\n", err)
			os.Exit(1)
		}
		outputWriter = bufio.NewWriter(outputFileHandle)
		defer outputFileHandle.Close()
		defer outputWriter.Flush()
	}

	// Initialize unique results map for deduplication
	uniqueResults = make(map[string]Result)

	// Start result collector goroutine (needed for JSON output or file output)
	if *jsonOutput || *outputFile != "" {
		collectorWg.Add(1)
		go func() {
			defer collectorWg.Done()
			for result := range resultChan {
				resultsMutex.Lock()
				// Deduplicate by URL+Service combination
				key := result.URL + "|" + result.Service
				if _, exists := uniqueResults[key]; !exists {
					uniqueResults[key] = result
					if *jsonOutput {
						results = append(results, result)
					}
				}
				resultsMutex.Unlock()
			}
		}()
	}

	// Start worker goroutines
	for i := 0; i < *concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for url := range urlChan {
				// Fetch the URL with protocol fallback (https first, then http)
				responseBody, workingURL, err := fetchURLWithFallback(url, time.Duration(*timeout)*time.Second, *userAgent)
				if err != nil {
					// Both protocols failed, skip to next URL
					continue
				}

				// Check against all fingerprints
				for _, fp := range fingerprints {
					matched, isMatch := checkFingerprint(fp, responseBody)
					if isMatch {
						result := Result{
							Service:     fp.Service,
							Severity:    fp.Severity,
							URL:         workingURL,
							Fingerprint: matched,
						}

						if *jsonOutput || *outputFile != "" {
							// Send to result channel for JSON/file output
							resultChan <- result
						}

						// Always output to stdout (unless JSON mode)
						if !*jsonOutput {
							formatOutput(fp.Service, fp.Severity, workingURL, matched, *noColor)
						}
					}
				}
			}
		}()
	}

	// Send URLs to workers
	for _, url := range urls {
		urlChan <- url
	}
	close(urlChan)

	// Wait for all workers to finish
	wg.Wait()
	close(resultChan)

	// Wait for result collector to finish (if JSON output or file output)
	if *jsonOutput || *outputFile != "" {
		collectorWg.Wait()

		if *jsonOutput {
			resultsMutex.Lock()
			jsonData, err := json.MarshalIndent(results, "", "  ")
			resultsMutex.Unlock()
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error marshaling JSON: %v\n", err)
				os.Exit(1)
			}
			fmt.Println(string(jsonData))
		}

		// Write unique results to file
		if *outputFile != "" {
			resultsMutex.Lock()
			for _, result := range uniqueResults {
				fingerprintStr := strings.Join(result.Fingerprint, ", ")
				line := fmt.Sprintf("[%s] [%s] %s [%s]\n", result.Service, result.Severity, result.URL, fingerprintStr)
				if _, err := outputWriter.WriteString(line); err != nil {
					fmt.Fprintf(os.Stderr, "Error writing to output file: %v\n", err)
					resultsMutex.Unlock()
					os.Exit(1)
				}
			}
			resultsMutex.Unlock()
			outputWriter.Flush()
			if *verbose {
				fmt.Fprintf(os.Stderr, "[*] Saved %d unique results to %s\n", len(uniqueResults), *outputFile)
			}
		}
	}
}

package main

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, "Uso: linkedin-video-dl <URL-del-post>\n")
		fmt.Fprintf(os.Stderr, "Ejemplo: linkedin-video-dl \"https://www.linkedin.com/posts/midudev_...\"\n")
		os.Exit(1)
	}

	postURL := os.Args[1]

	if !strings.Contains(postURL, "linkedin.com") {
		fmt.Fprintf(os.Stderr, "Error: La URL no parece ser de LinkedIn\n")
		os.Exit(1)
	}

	fmt.Println("Obteniendo página del post...")

	html, err := fetchPage(postURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error al obtener la página: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("Buscando URLs de video...")

	videoURLs := extractVideoURLs(html)
	if len(videoURLs) == 0 {
		fmt.Fprintf(os.Stderr, "No se encontraron videos en este post.\n")
		fmt.Fprintf(os.Stderr, "Posibles razones:\n")
		fmt.Fprintf(os.Stderr, "  - El post no contiene video\n")
		fmt.Fprintf(os.Stderr, "  - El post es privado o requiere autenticación\n")
		fmt.Fprintf(os.Stderr, "  - LinkedIn bloqueó la petición\n")
		os.Exit(1)
	}

	// Pick the best quality (longest URL usually has highest quality params)
	videoURL := pickBestVideo(videoURLs)
	fmt.Printf("Video encontrado: %s...\n", videoURL[:min(80, len(videoURL))])

	filename := buildFilename(postURL)
	fmt.Printf("Descargando a: %s\n", filename)

	err = downloadFile(videoURL, filename)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error al descargar: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("\nDescarga completada: %s\n", filename)
}

func fetchPage(pageURL string) (string, error) {
	client := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			req.Header.Set("User-Agent", userAgent)
			return nil
		},
	}

	req, err := http.NewRequest("GET", pageURL, nil)
	if err != nil {
		return "", err
	}

	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.5")
	req.Header.Set("Connection", "keep-alive")

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	return string(body), nil
}

func extractVideoURLs(html string) []string {
	seen := make(map[string]bool)
	var urls []string

	// Pattern 1: dms.licdn.com video URLs (main CDN)
	patterns := []*regexp.Regexp{
		regexp.MustCompile(`https?://dms\.licdn\.com/playlist/[^\s"'\\]+\.mp4[^\s"'\\]*`),
		regexp.MustCompile(`https?://dms\.licdn\.com/playlist/vid/[^\s"'\\]+`),
		regexp.MustCompile(`https?://[a-z0-9-]+\.licdn\.com/[^\s"'\\]*video[^\s"'\\]*\.mp4[^\s"'\\]*`),
	}

	for _, pattern := range patterns {
		matches := pattern.FindAllString(html, -1)
		for _, m := range matches {
			cleaned := cleanURL(m)
			if cleaned != "" && !seen[cleaned] {
				seen[cleaned] = true
				urls = append(urls, cleaned)
			}
		}
	}

	// Pattern 2: Encoded URLs (LinkedIn often HTML-encodes or unicode-escapes URLs)
	encodedPattern := regexp.MustCompile(`https?:%2F%2Fdms\.licdn\.com%2F[^\s"'\\]+`)
	for _, m := range encodedPattern.FindAllString(html, -1) {
		decoded, err := url.QueryUnescape(m)
		if err == nil {
			cleaned := cleanURL(decoded)
			if cleaned != "" && !seen[cleaned] {
				seen[cleaned] = true
				urls = append(urls, cleaned)
			}
		}
	}

	// Pattern 3: Unicode-escaped URLs (\u002F = /)
	unescaped := strings.ReplaceAll(html, `\u002F`, `/`)
	unescaped = strings.ReplaceAll(unescaped, `\/`, `/`)
	for _, pattern := range patterns {
		matches := pattern.FindAllString(unescaped, -1)
		for _, m := range matches {
			cleaned := cleanURL(m)
			if cleaned != "" && !seen[cleaned] {
				seen[cleaned] = true
				urls = append(urls, cleaned)
			}
		}
	}

	// Pattern 4: Look for video src in data attributes or JSON
	videoSrcPattern := regexp.MustCompile(`"src"\s*:\s*"(https?://[^"]*licdn\.com[^"]*)"`)
	for _, match := range videoSrcPattern.FindAllStringSubmatch(html, -1) {
		if len(match) > 1 {
			cleaned := cleanURL(match[1])
			if cleaned != "" && !seen[cleaned] {
				seen[cleaned] = true
				urls = append(urls, cleaned)
			}
		}
	}

	// Pattern 5: contentUrl in JSON-LD
	contentURLPattern := regexp.MustCompile(`"contentUrl"\s*:\s*"(https?://[^"]+)"`)
	for _, match := range contentURLPattern.FindAllStringSubmatch(html, -1) {
		if len(match) > 1 {
			cleaned := cleanURL(match[1])
			if cleaned != "" && !seen[cleaned] {
				seen[cleaned] = true
				urls = append(urls, cleaned)
			}
		}
	}

	return urls
}

func cleanURL(rawURL string) string {
	// Remove trailing punctuation/quotes
	rawURL = strings.TrimRight(rawURL, `"'\;,)>]}`)

	// Unescape common HTML entities
	rawURL = strings.ReplaceAll(rawURL, "&amp;", "&")

	// Unescape unicode forward slashes
	rawURL = strings.ReplaceAll(rawURL, `\u002F`, `/`)
	rawURL = strings.ReplaceAll(rawURL, `\/`, `/`)

	// Validate it's a proper URL
	_, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}

	return rawURL
}

func pickBestVideo(urls []string) string {
	// Prefer MP4 URLs, then longest URL (usually has quality params)
	best := urls[0]
	for _, u := range urls {
		if strings.Contains(u, ".mp4") && !strings.Contains(best, ".mp4") {
			best = u
			continue
		}
		if len(u) > len(best) {
			best = u
		}
	}
	return best
}

func buildFilename(postURL string) string {
	// Extract username and activity ID from URL
	parts := strings.Split(postURL, "/")
	name := "linkedin_video"

	for i, p := range parts {
		if p == "posts" && i+1 < len(parts) {
			slug := parts[i+1]
			// Remove query params
			slug = strings.Split(slug, "?")[0]
			name = slug
			break
		}
	}

	// Truncate if too long
	if len(name) > 80 {
		name = name[:80]
	}

	// Sanitize
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' {
			return '_'
		}
		return r
	}, name)

	return name + ".mp4"
}

type progressWriter struct {
	total      int64
	downloaded int64
	lastPrint  time.Time
}

func (pw *progressWriter) Write(p []byte) (int, error) {
	n := len(p)
	pw.downloaded += int64(n)

	if time.Since(pw.lastPrint) > 200*time.Millisecond || pw.downloaded == pw.total {
		pw.lastPrint = time.Now()
		if pw.total > 0 {
			pct := float64(pw.downloaded) / float64(pw.total) * 100
			bar := buildProgressBar(pct, 40)
			fmt.Fprintf(os.Stderr, "\r  %s %.1f%% (%s / %s)",
				bar, pct,
				formatBytes(pw.downloaded),
				formatBytes(pw.total))
		} else {
			fmt.Fprintf(os.Stderr, "\r  Descargado: %s", formatBytes(pw.downloaded))
		}
	}

	return n, nil
}

func buildProgressBar(pct float64, width int) string {
	filled := int(pct / 100 * float64(width))
	if filled > width {
		filled = width
	}
	return "[" + strings.Repeat("█", filled) + strings.Repeat("░", width-filled) + "]"
}

func formatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

func downloadFile(videoURL, filename string) error {
	// Check if file already exists
	if _, err := os.Stat(filename); err == nil {
		return fmt.Errorf("el archivo %s ya existe", filename)
	}

	client := &http.Client{Timeout: 10 * time.Minute}

	req, err := http.NewRequest("GET", videoURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", "https://www.linkedin.com/")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d al descargar video", resp.StatusCode)
	}

	// Verify it looks like a video
	ct := resp.Header.Get("Content-Type")
	if ct != "" && !strings.Contains(ct, "video") && !strings.Contains(ct, "octet-stream") && !strings.Contains(ct, "mp4") {
		return fmt.Errorf("respuesta no parece ser un video (Content-Type: %s)", ct)
	}

	tmpFile := filename + ".tmp"
	out, err := os.Create(tmpFile)
	if err != nil {
		return err
	}

	pw := &progressWriter{total: resp.ContentLength}

	_, err = io.Copy(out, io.TeeReader(resp.Body, pw))
	out.Close()
	if err != nil {
		os.Remove(tmpFile)
		return err
	}

	fmt.Fprintln(os.Stderr)

	return os.Rename(tmpFile, filepath.Clean(filename))
}

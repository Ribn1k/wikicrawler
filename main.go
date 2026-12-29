package main

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed index.html
var indexPage []byte

//go:embed schema.sql
var schemaSQL string

var ErrTitleNotFound = errors.New("page not found")
var ErrNoTitle = errors.New("no title in user query")
var ClientTimeout = 15 * time.Second
var CtxTimeout = 5 * time.Minute

var MyClient = &http.Client{Timeout: ClientTimeout}

type WikiResponse struct {
	Batchcomplete bool         `json:"batchcomplete"`
	Continue      WikiContinue `json:"continue"`
	Query         WikiQuery    `json:"query"`
	Error         WikiError    `json:"error"`
}

type WikiError struct {
	Code string `json:"code"`
	Info string `json:"info"`
}

type WikiContinue struct {
	Plcontinue string `json:"plcontinue"`
	Continue   string `json:"continue"`
}

type WikiQuery struct {
	Pages []WikiPage `json:"pages"`
}

type WikiPage struct {
	Missing       bool       `json:"missing"`
	Pageid        int        `json:"pageid"`
	Ns            int        `json:"ns"`
	Title         string     `json:"title"`
	Links         []WikiLink `json:"links"`
	Invalid       bool       `json:"invalid"`
	InvalidReason string     `json:"invalidreason"`
}

type WikiLink struct {
	Ns    int    `json:"ns"`
	Title string `json:"title"`
}

type queueItem struct {
	Title  string
	depth  int
	parent string
}

type pageResult struct {
	titles     []string
	plcontinue string
	pageTitle  string
}

type crawledPage struct {
	Length int    `json:"length"`
	Depth  int    `json:"depth"`
	Title  string `json:"title"`
	Parent string `json:"parent"`
}

type crawledError struct {
	Error string `json:"error"`
}

type crawlConfig struct {
	start    string
	maxDepth int
	maxPages int
}

const (
	apiURL         = "https://ru.wikipedia.org/w/api.php"
	userAgent      = "wikicrawler-bot/0.1 (https://github.com/Ribn1k/wikicrawler)"
	defaultDepth   = 1
	defaultMaxPage = 10
	maxPagesLimit  = 400
	maxDepth       = 20
)

func main() {

	db, err := sql.Open("sqlite", "wikicrawler.db?_pragma=foreign_keys(1)")
	if err != nil {
		log.Println(err)
		return
	}
	defer db.Close()

	_, err = db.Exec(schemaSQL)
	if err != nil {
		log.Println(err)
		return
	}

	http.HandleFunc("GET /crawl", crawlHandler)
	http.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(indexPage)
	})
	err = http.ListenAndServe("localhost:40123", nil)
	if err != nil {
		log.Println(err)
	}

}

func crawlHandler(w http.ResponseWriter, r *http.Request) {

	q := r.URL.Query()
	strdepth := q.Get("depth")
	strmax := q.Get("max")

	title := q.Get("title")

	if title == "" {
		http.Error(w, "no title name", http.StatusBadRequest)
		return
	}

	cfg := crawlConfig{
		start:    title,
		maxDepth: defaultDepth,
		maxPages: defaultMaxPage,
	}

	if strdepth != "" {
		depth, err := strconv.Atoi(strdepth)
		if err != nil {
			msg := fmt.Sprintf("depth must be an integer, got: %v", strdepth)
			http.Error(w, msg, http.StatusBadRequest)
			return
		}
		if depth < 0 || depth > maxDepth {
			msg := fmt.Sprintf("depth must be between 0 and %d, got %d", maxDepth, depth)
			http.Error(w, msg, http.StatusBadRequest)
			return
		}
		cfg.maxDepth = depth
	}

	if strmax != "" {
		maxpages, err := strconv.Atoi(strmax)
		if err != nil {
			msg := fmt.Sprintf("max must be an integer, got: %v", strmax)
			http.Error(w, msg, http.StatusBadRequest)
			return
		}
		if maxpages < 1 || maxpages > maxPagesLimit {
			msg := fmt.Sprintf("max must be between 1 and %d, got %d", maxPagesLimit, maxpages)
			http.Error(w, msg, http.StatusBadRequest)
			return
		}
		cfg.maxPages = maxpages
	}

	ctx, cancel := context.WithTimeout(r.Context(), CtxTimeout)
	defer cancel()

	rc := http.NewResponseController(w)

	var sent bool

	err := crawl(ctx, cfg, func(cp crawledPage) {

		sent = true
		enc := json.NewEncoder(w)
		err := enc.Encode(cp)
		if err != nil {
			log.Println(err)
			return
		}

		err = rc.Flush()
		if err != nil {
			log.Println(err)
			return
		}
	})

	if err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}

		log.Println(err)
		if !sent {
			http.Error(w, "failed to load pages from Wikipedia", http.StatusBadGateway)
			return
		} else {
			enc := json.NewEncoder(w)
			err := enc.Encode(crawledError{Error: "failed to load pages from Wikipedia"})
			if err != nil {
				log.Println(err)
				return
			}
		}

	}
}

func crawl(ctx context.Context, cfg crawlConfig, crawled func(crawledPage)) error {

	queue := []queueItem{
		{Title: cfg.start, depth: 0},
	}

	visited := map[string]bool{
		cfg.start: true,
	}

	cntr := 0

	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for len(queue) != 0 && cntr < cfg.maxPages {

		firstQueueItem := queue[0]

		queue = queue[1:]

		redirTitle, links, err := fetchLinks(ctx, firstQueueItem.Title, ticker.C)

		if errors.Is(err, ErrTitleNotFound) {
			fmt.Printf("No page %v \n", firstQueueItem.Title)
			continue
		}
		if err != nil {
			return fmt.Errorf("Error in fetch links: %w", err)
		}

		if redirTitle != firstQueueItem.Title {
			if visited[redirTitle] {
				continue
			}

			visited[redirTitle] = true

		}

		if firstQueueItem.depth < cfg.maxDepth {
			for _, pagename := range links {
				if !visited[pagename] {
					visited[pagename] = true
					queue = append(queue, queueItem{Title: pagename, depth: firstQueueItem.depth + 1, parent: redirTitle})
				}
			}
		}
		cntr++

		cp := crawledPage{Title: redirTitle, Depth: firstQueueItem.depth, Length: len(links), Parent: firstQueueItem.parent}
		crawled(cp)
	}

	return nil
}

func fetchLinks(ctx context.Context, title string, ch <-chan time.Time) (string, []string, error) {
	var titles []string
	var redirTitle string
	var continueTitle string
	maxPages := 50

	for {
		if maxPages <= 0 {
			return "", nil, fmt.Errorf("too many continuation pages")
		}

		pageRes, err := fetchLinksPage(ctx, title, continueTitle, ch)

		if err != nil {
			return "", nil, fmt.Errorf("fetchLinksPage error: %w", err)
		}

		redirTitle = pageRes.pageTitle

		continueTitle = pageRes.plcontinue

		titles = append(titles, pageRes.titles...)

		if pageRes.plcontinue == "" {
			break
		}
		maxPages--
	}

	return redirTitle, titles, nil

}

func fetchLinksPage(ctx context.Context, title string, continueTitle string, ch <-chan time.Time) (pageResult, error) {

	if title == "" {
		return pageResult{}, ErrNoTitle
	}

	params := url.Values{}

	params.Set("action", "query")
	params.Set("format", "json")
	params.Set("formatversion", "2")
	params.Set("prop", "links")
	params.Set("plnamespace", "0")
	params.Set("pllimit", "max")
	params.Set("titles", title)
	params.Set("redirects", "1")

	if continueTitle != "" {
		params.Set("plcontinue", continueTitle)
	}

	fullURL := apiURL + "?" + params.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return pageResult{}, err
	}
	req.Header.Set("User-Agent", userAgent)

	select {
	case <-ch:
	case <-ctx.Done():
		return pageResult{}, ctx.Err()
	}

	resp, err := MyClient.Do(req)

	if err != nil {
		return pageResult{}, err
	}

	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return pageResult{}, fmt.Errorf("Title %q; Statuscode: %v", title, resp.StatusCode)
	}

	var body WikiResponse

	err = json.NewDecoder(resp.Body).Decode(&body)

	if err != nil {
		return pageResult{}, fmt.Errorf("Title %q; error: %w", title, err)
	}

	if body.Error != (WikiError{}) {
		return pageResult{}, fmt.Errorf("Title %q; code: %v, error: %v,", title, body.Error.Code, body.Error.Info)
	}

	if len(body.Query.Pages) != 1 {
		return pageResult{}, fmt.Errorf("Title %q; Not correct pages quantity return %v", title, len(body.Query.Pages))
	}

	page := body.Query.Pages[0]

	if page.Invalid {
		return pageResult{}, fmt.Errorf("Title %q; Page is invalid: %q", title, page.InvalidReason)
	}

	if page.Missing {
		return pageResult{}, fmt.Errorf("Title %q error: %w", title, ErrTitleNotFound)
	}

	titles := make([]string, len(page.Links))
	for i := 0; i < len(page.Links); i++ {
		titles[i] = page.Links[i].Title
	}

	return pageResult{
		pageTitle:  page.Title,
		titles:     titles,
		plcontinue: body.Continue.Plcontinue,
	}, nil

}

func savePage(db *sql.DB, title string, links []string) error {

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	res, err := tx.Exec("INSERT INTO titles (name, fetched_at) VALUES (?, ?)", title, time.Now().Unix())
	if err != nil {
		return err
	}

	pageID, err := res.LastInsertId()
	if err != nil {
		return err
	}

	for _, onelink := range links {

		_, err = tx.Exec("INSERT INTO links (name, page_id) VALUES (?, ?)", onelink, pageID)
		if err != nil {
			return err
		}

	}

	return tx.Commit()
}

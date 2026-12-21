package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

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
	length int
	depth  int
	title  string
	parent string
}

type crawConfig struct {
	start    string
	maxDepth int
	maxPages int
}

const (
	apiURL    = "https://ru.wikipedia.org/w/api.php"
	userAgent = "wikicrawler-bot/0.1 (https://github.com/Ribn1k/wikicrawler)"
)

func (r crawledPage) render() {
	fmt.Printf("Quantity: %v, Depth: %v, Title: %v, Parent: %v \n", r.length, r.depth, r.title, r.parent)
}

func main() {
	title := flag.String("title", "Гравитация", "wikipedia title")
	depth := flag.Int("depth", 1, "max depth")
	maxPage := flag.Int("max", 10, "max amount of pages")

	flag.Parse()

	if *maxPage <= 0 {
		fmt.Printf("No correct max page value: %v \n", *maxPage)
		return
	}

	if *depth < 0 {
		fmt.Printf("No correct depth value: %v \n", *depth)
		return
	}
	cfg := crawConfig{start: *title, maxDepth: *depth, maxPages: *maxPage}

	ctx, cancel := context.WithTimeout(context.Background(), CtxTimeout)
	defer cancel()
	err := crawl(ctx, cfg, func(cp crawledPage) { cp.render() })

	if err != nil {
		fmt.Printf("Error, %v \n", err)
	}
}

func crawl(ctx context.Context, cfg crawConfig, crawled func(crawledPage)) error {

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

		fr := crawledPage{title: redirTitle, depth: firstQueueItem.depth, length: len(links), parent: firstQueueItem.parent}
		crawled(fr)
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

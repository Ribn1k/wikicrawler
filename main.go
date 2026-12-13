package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

var ErrTitleNotFound = errors.New("page not found")
var ErrNoTitle = errors.New("no title in user query")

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
	Title string
	depth int
}

const (
	apiURL    = "https://ru.wikipedia.org/w/api.php"
	userAgent = "wikicrawler-bot/0.1 (https://github.com/Ribn1k/wikicrawler)"
)

func main() {
	err := crawl("Гравитация", 1, 10)
	if err != nil {
		fmt.Printf("Error, %v \n", err)
	}
}

func crawl(start string, maxDepth, maxPages int) error {
	queue := []queueItem{
		{Title: start, depth: 0},
	}

	visited := map[string]bool{
		start: true,
	}

	cntr := 0

	for len(queue) != 0 && cntr < maxPages {

		firstQueueItem := queue[0]

		queue = queue[1:]

		links, err := fetchLinks(firstQueueItem.Title)
		time.Sleep(300 * time.Millisecond)

		if errors.Is(err, ErrTitleNotFound) {
			fmt.Printf("No page %v \n", firstQueueItem.Title)
			continue
		}
		if err != nil {
			return fmt.Errorf("Error in fetch links: %w", err)
		}

		if firstQueueItem.depth < maxDepth {
			for _, pagename := range links {
				if !visited[pagename] {
					visited[pagename] = true
					queue = append(queue, queueItem{Title: pagename, depth: firstQueueItem.depth + 1})
				}
			}
		}
		cntr++
		//print
		fmt.Printf("Quantity: %v, Depth: %v, Title: %v \n", len(links), firstQueueItem.depth, firstQueueItem.Title)
	}

	return nil
}

func fetchLinks(title string) ([]string, error) {
	var titles []string
	var continueTitle string
	maxPages := 50

	for {
		if maxPages <= 0 {
			return nil, fmt.Errorf("too many continuation pages")
		}

		newTitlesBatch, newContinueTitle, err := fetchLinksPage(title, continueTitle)

		if err != nil {
			return nil, fmt.Errorf("fetchLinksPage error: %w", err)
		}

		continueTitle = newContinueTitle

		titles = append(titles, newTitlesBatch...)

		if newContinueTitle == "" {
			break
		}

		time.Sleep(300 * time.Millisecond)
		maxPages--
	}

	return titles, nil

}

func fetchLinksPage(title string, continueTitle string) ([]string, string, error) {

	if title == "" {
		return nil, "", ErrNoTitle
	}

	params := url.Values{}

	params.Set("action", "query")
	params.Set("format", "json")
	params.Set("formatversion", "2")
	params.Set("prop", "links")
	params.Set("plnamespace", "0")
	params.Set("pllimit", "max")
	params.Set("titles", title)

	if continueTitle != "" {
		params.Set("plcontinue", continueTitle)
	}

	fullURL := apiURL + "?" + params.Encode()

	req, err := http.NewRequest(http.MethodGet, fullURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := http.DefaultClient.Do(req)

	if err != nil {
		return nil, "", err
	}

	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("Title %q; Statuscode: %v", title, resp.StatusCode)
	}

	var body WikiResponse

	err = json.NewDecoder(resp.Body).Decode(&body)

	if err != nil {
		return nil, "", fmt.Errorf("Title %q; error: %w", title, err)
	}

	if body.Error != (WikiError{}) {
		return nil, "", fmt.Errorf("Title %q; code: %v, error: %v,", title, body.Error.Code, body.Error.Info)
	}

	if len(body.Query.Pages) != 1 {
		return nil, "", fmt.Errorf("Title %q; Not correct pages quantity return %v", title, len(body.Query.Pages))
	}

	page := body.Query.Pages[0]

	if page.Invalid {
		return nil, "", fmt.Errorf("Title %q; Page is invalid: %q", title, page.InvalidReason)
	}

	if page.Missing {
		return nil, "", fmt.Errorf("Title %q error: %w", title, ErrTitleNotFound)
	}

	titles := make([]string, len(page.Links))
	for i := 0; i < len(page.Links); i++ {
		titles[i] = page.Links[i].Title
	}

	return titles, body.Continue.Plcontinue, nil

}

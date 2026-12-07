package main

import (
	"fmt"
	"log"
	"net/http"
	"net/url"
)

const (
	apiURL    = "https://ru.wikipedia.org/w/api.php"
	userAgent = "wikicrawler-bot/0.1 (https://github.com/Ribn1k/wikicrawler)"
)

func main() {
	fmt.Println(fetchLinks("гравитация"))
}

func fetchLinks(title string) ([]string, error) {

	params := url.Values{}

	params.Set("action", "query")
	params.Set("format", "json")
	params.Set("formatversion", "2")
	params.Set("prop", "links")
	params.Set("plnamespace", "0")
	params.Set("pllimit", "1")
	params.Set("titles", title)

	fullURL := apiURL + "?" + params.Encode()

	req, err := http.NewRequest(http.MethodGet, fullURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)

	log.Printf("request URL: %v", req.URL)

	resp, err := http.DefaultClient.Do(req) // отправляем

	if err != nil {
		return nil, err // сеть упала, DNS не нашёлся и т.п.
	}

	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		err = fmt.Errorf("Statuscode: %v", resp.StatusCode)
		return nil, err
	}

	log.Printf("response code: %v", resp.StatusCode)

	return nil, nil
}

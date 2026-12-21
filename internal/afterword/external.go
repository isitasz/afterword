package afterword

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

type bookMetadata struct {
	Author, Year, Cover, Genre string
	Pages                      int
	Chapters                   int
}

// The books catalog keeps its existing API and database identifiers.
func (a *App) searchWrittenWork(ctx context.Context, title string, manga bool) bookMetadata {
	if manga {
		return a.searchManga(ctx, title)
	}
	return a.searchBook(ctx, title)
}

type anilistManga struct {
	ID    int `json:"id"`
	Title struct {
		Romaji  string `json:"romaji"`
		English string `json:"english"`
		Native  string `json:"native"`
	} `json:"title"`
	Synonyms  []string `json:"synonyms"`
	Chapters  int      `json:"chapters"`
	StartDate struct {
		Year int `json:"year"`
	} `json:"startDate"`
	CoverImage struct {
		ExtraLarge string `json:"extraLarge"`
		Large      string `json:"large"`
	} `json:"coverImage"`
	Staff struct {
		Edges []struct {
			Role string `json:"role"`
			Node struct {
				Name struct {
					Full string `json:"full"`
				} `json:"name"`
			} `json:"node"`
		} `json:"edges"`
	} `json:"staff"`
}

func (a *App) searchManga(ctx context.Context, title string) bookMetadata {
	const query = `query ($search: String!) {
	  Page(page: 1, perPage: 12) {
	    media(search: $search, type: MANGA, format_in: [MANGA, ONE_SHOT]) {
	      id title { romaji english native } synonyms chapters startDate { year }
	      coverImage { extraLarge large }
	      staff(perPage: 10) { edges { role node { name { full } } } }
	    }
	  }
	}`
	body, err := json.Marshal(map[string]any{"query": query, "variables": map[string]string{"search": title}})
	if err != nil {
		return bookMetadata{}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://graphql.anilist.co", bytes.NewReader(body))
	if err != nil {
		return bookMetadata{}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return bookMetadata{}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return bookMetadata{}
	}
	var result struct {
		Data struct {
			Page struct {
				Media []anilistManga `json:"media"`
			} `json:"Page"`
		} `json:"data"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&result) != nil {
		return bookMetadata{}
	}
	var best anilistManga
	bestScore := 0.0
	for _, item := range result.Data.Page.Media {
		for _, name := range append([]string{item.Title.Romaji, item.Title.English, item.Title.Native}, item.Synonyms...) {
			if name == "" {
				continue
			}
			if score := titleScore(title, name); score > bestScore {
				best, bestScore = item, score
			}
		}
	}
	if bestScore < .70 || best.ID == 0 {
		return bookMetadata{}
	}
	authors := []string{}
	seen := map[string]bool{}
	for _, edge := range best.Staff.Edges {
		role := strings.ToLower(edge.Role)
		name := edge.Node.Name.Full
		if name != "" && !seen[name] && (strings.Contains(role, "story") || strings.Contains(role, "art") || strings.Contains(role, "creator")) {
			authors = append(authors, name)
			seen[name] = true
		}
	}
	year := ""
	if best.StartDate.Year > 0 {
		year = strconv.Itoa(best.StartDate.Year)
	}
	return bookMetadata{Author: strings.Join(authors, ", "), Year: year,
		Cover: firstNonempty(best.CoverImage.ExtraLarge, best.CoverImage.Large), Chapters: best.Chapters}
}

type goodreadsItem struct {
	Title  string `json:"title"`
	Image  string `json:"imageUrl"`
	Author struct {
		Name string `json:"name"`
	} `json:"author"`
}
type goodreadsResult struct{ Title, Author, Cover string }

func (a *App) searchBook(ctx context.Context, title string) bookMetadata {
	var goodreads goodreadsResult
	request, _ := http.NewRequestWithContext(ctx, "GET", "https://www.goodreads.com/book/auto_complete?format=json&q="+url.QueryEscape(title), nil)
	if request != nil {
		request.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Afterword/1.0)")
		request.Header.Set("Accept", "application/json")
		if response, err := a.httpClient.Do(request); err == nil {
			var items []goodreadsItem
			if response.StatusCode == 200 && json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(&items) == nil {
				best := 0.0
				for _, item := range items {
					score := titleScore(title, item.Title)
					if score > best {
						best = score
						goodreads = goodreadsResult{Title: item.Title, Author: item.Author.Name, Cover: item.Image}
					}
				}
			}
			response.Body.Close()
		}
	}
	if goodreads.Title != "" && titleScore(title, goodreads.Title) >= .70 {
		if google, ok := a.searchGoogleBook(ctx, title); ok {
			if google.Author == "" {
				google.Author = goodreads.Author
			}
			return google
		}
		if open, ok := a.searchOpenLibrary(ctx, title); ok {
			if open.Author == "" {
				open.Author = goodreads.Author
			}
			if open.Cover == "" {
				open.Cover = goodreads.Cover
			}
			return open
		}
		return bookMetadata{Author: goodreads.Author, Cover: goodreads.Cover}
	}
	if google, ok := a.searchGoogleBook(ctx, title); ok {
		return google
	}
	if open, ok := a.searchOpenLibrary(ctx, title); ok {
		return open
	}
	return bookMetadata{}
}

func (a *App) searchGoogleBook(ctx context.Context, title string) (bookMetadata, bool) {
	key, _ := a.externalKey(ctx, "GoogleBooksApiKey")
	queries := []string{"intitle:" + title, title, normalizeText(title)}
	words := strings.Fields(normalizeText(title))
	ignored := map[string]bool{"o": true, "a": true, "os": true, "as": true, "um": true, "uma": true, "de": true, "do": true, "da": true, "dos": true, "das": true, "e": true, "em": true, "no": true, "na": true, "nos": true, "nas": true}
	var useful []string
	for _, w := range words {
		if len([]rune(w)) >= 3 && !ignored[w] {
			useful = append(useful, w)
		}
	}
	if len(useful) >= 2 {
		queries = append(queries, strings.Join(useful[:min(8, len(useful))], " "))
	}
	seen := map[string]bool{}
	best := bookMetadata{}
	bestScore := 0.0
	for _, query := range queries {
		if seen[query] {
			continue
		}
		seen[query] = true
		u := "https://www.googleapis.com/books/v1/volumes?q=" + url.QueryEscape(query) + "&maxResults=40"
		if key != "" {
			u += "&key=" + url.QueryEscape(key)
		}
		var result struct {
			Items []struct {
				Volume struct {
					Title         string            `json:"title"`
					Authors       []string          `json:"authors"`
					Categories    []string          `json:"categories"`
					PageCount     int               `json:"pageCount"`
					PublishedDate string            `json:"publishedDate"`
					Images        map[string]string `json:"imageLinks"`
				} `json:"volumeInfo"`
			} `json:"items"`
		}
		if !a.fetchJSON(ctx, u, &result) {
			continue
		}
		for _, item := range result.Items {
			score := titleScore(title, item.Volume.Title)
			if score >= .70 && score > bestScore {
				bestScore = score
				year := ""
				if len(item.Volume.PublishedDate) >= 4 {
					year = item.Volume.PublishedDate[:4]
				}
				cover := ""
				for _, name := range []string{"large", "medium", "small", "thumbnail"} {
					if item.Volume.Images[name] != "" {
						cover = item.Volume.Images[name]
						break
					}
				}
				cover = strings.ReplaceAll(cover, "http:", "https:")
				best = bookMetadata{Author: strings.Join(item.Volume.Authors, ", "), Year: year, Cover: cover, Genre: strings.Join(item.Volume.Categories, ", "), Pages: item.Volume.PageCount}
			}
		}
		if bestScore >= .90 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	return best, bestScore >= .70
}

func (a *App) searchOpenLibrary(ctx context.Context, title string) (bookMetadata, bool) {
	queries := []string{title, normalizeText(title)}
	words := strings.Fields(normalizeText(title))
	if len(words) >= 2 {
		queries = append(queries, strings.Join(words[:min(8, len(words))], " "))
	}
	for _, query := range uniqueStrings(queries) {
		u := "https://openlibrary.org/search.json?q=" + url.QueryEscape(query) + "&fields=title,author_name,subject,first_publish_year,cover_i,number_of_pages,number_of_pages_median&limit=20"
		var result struct {
			Docs []struct {
				Title      string   `json:"title"`
				Authors    []string `json:"author_name"`
				Subjects   []string `json:"subject"`
				Pages      int      `json:"number_of_pages"`
				PageMedian int      `json:"number_of_pages_median"`
				Year       int      `json:"first_publish_year"`
				CoverID    int      `json:"cover_i"`
			} `json:"docs"`
		}
		if !a.fetchJSON(ctx, u, &result) {
			continue
		}
		bestScore := 0.0
		var best *struct {
			Title      string   `json:"title"`
			Authors    []string `json:"author_name"`
			Subjects   []string `json:"subject"`
			Pages      int      `json:"number_of_pages"`
			PageMedian int      `json:"number_of_pages_median"`
			Year       int      `json:"first_publish_year"`
			CoverID    int      `json:"cover_i"`
		}
		for i := range result.Docs {
			score := titleScore(title, result.Docs[i].Title)
			if score >= .70 && score > bestScore {
				bestScore = score
				best = &result.Docs[i]
			}
		}
		if best != nil {
			cover := ""
			if best.CoverID > 0 {
				cover = fmt.Sprintf("https://covers.openlibrary.org/b/id/%d-L.jpg", best.CoverID)
			}
			year := ""
			if best.Year > 0 {
				year = strconv.Itoa(best.Year)
			}
			pages := best.Pages
			if pages == 0 {
				pages = best.PageMedian
			}
			return bookMetadata{Author: strings.Join(best.Authors, ", "), Year: year, Cover: cover, Genre: strings.Join(best.Subjects[:min(3, len(best.Subjects))], ", "), Pages: pages}, true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return bookMetadata{}, false
}

func (a *App) fetchCover(raw string) ([]byte, string) {
	if raw == "" {
		return nil, ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if request == nil {
		return nil, ""
	}
	response, err := a.httpClient.Do(request)
	if err != nil {
		return nil, ""
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, ""
	}
	contentType := strings.ToLower(strings.TrimSpace(strings.Split(response.Header.Get("Content-Type"), ";")[0]))
	if !strings.HasPrefix(contentType, "image/") {
		return nil, ""
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 10<<20))
	if err != nil || len(data) == 0 {
		return nil, ""
	}
	return data, contentType
}

type gameMetadata struct{ Poster, Link, Detail string }

type igdbGameResult struct {
	Name             string `json:"name"`
	Slug             string `json:"slug"`
	URL              string `json:"url"`
	FirstReleaseDate int64  `json:"first_release_date"`
	Cover            *struct {
		URL string `json:"url"`
	} `json:"cover"`
	Genres []struct {
		Name string `json:"name"`
	} `json:"genres"`
}

func (a *App) igdbAppToken(ctx context.Context) (string, error) {
	a.igdbTokenMu.Lock()
	defer a.igdbTokenMu.Unlock()
	if a.igdbToken != "" && time.Now().Before(a.igdbTokenExpires) {
		return a.igdbToken, nil
	}
	clientID, err := a.externalKey(ctx, "IgdbClientId")
	if err != nil || strings.TrimSpace(clientID) == "" {
		return "", fmt.Errorf("IGDB client ID is not configured")
	}
	clientSecret, err := a.externalKey(ctx, "IgdbClientSecret")
	if err != nil || strings.TrimSpace(clientSecret) == "" {
		return "", fmt.Errorf("IGDB client secret is not configured")
	}
	form := url.Values{"client_id": {clientID}, "client_secret": {clientSecret}, "grant_type": {"client_credentials"}}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://id.twitch.tv/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := a.httpClient.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", fmt.Errorf("Twitch token endpoint returned %s", response.Status)
	}
	var tokenResponse struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&tokenResponse); err != nil || tokenResponse.AccessToken == "" {
		return "", fmt.Errorf("Twitch token response was invalid")
	}
	a.igdbToken = tokenResponse.AccessToken
	validFor := time.Duration(tokenResponse.ExpiresIn)*time.Second - time.Minute
	if validFor <= 0 {
		validFor = time.Minute
	}
	a.igdbTokenExpires = time.Now().Add(validFor)
	return a.igdbToken, nil
}

func (a *App) queryIGDBGames(ctx context.Context, clientID, token, query string) []igdbGameResult {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.igdb.com/v4/games", strings.NewReader(query))
	if err != nil {
		return nil
	}
	request.Header.Set("Client-ID", clientID)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "text/plain")
	response, err := a.httpClient.Do(request)
	if err != nil {
		return nil
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil
	}
	var results []igdbGameResult
	if json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&results) != nil {
		return nil
	}
	return results
}

func igdbTitleVariants(title string) []string {
	variants := []string{title}
	words := strings.Fields(title)
	for index, word := range words {
		if normalizeText(word) == "gta" {
			words[index] = "grand theft auto"
		}
	}
	expanded := strings.Join(words, " ")
	if normalizeText(expanded) != normalizeText(title) {
		variants = append(variants, expanded)
	}
	return variants
}

func bestIGDBGame(results []igdbGameResult, title, requestedYear string) (igdbGameResult, float64, bool) {
	variants := igdbTitleVariants(title)
	bestIndex, bestScore := -1, 0.0
	for index, result := range results {
		if requestedYear != "" {
			if result.FirstReleaseDate == 0 || time.Unix(result.FirstReleaseDate, 0).UTC().Format("2006") != requestedYear {
				continue
			}
		}
		for _, variant := range variants {
			if normalizeText(result.Name) == normalizeText(variant) {
				return result, 1, true
			}
		}
		score := titleScore(title, result.Name)
		for _, variant := range variants[1:] {
			if variantScore := titleScore(variant, result.Name); variantScore > score {
				score = variantScore
			}
		}
		if score > bestScore {
			bestIndex, bestScore = index, score
		}
	}
	if bestIndex < 0 || bestScore < .68 {
		return igdbGameResult{}, 0, false
	}
	return results[bestIndex], bestScore, true
}

func (a *App) searchIGDB(ctx context.Context, title, requestedYear string) (gameMetadata, bool) {
	var yearInTitle string
	title, yearInTitle = parseYear(title)
	if requestedYear == "" {
		requestedYear = yearInTitle
	}
	token, err := a.igdbAppToken(ctx)
	if err != nil {
		return gameMetadata{}, false
	}
	clientID, err := a.externalKey(ctx, "IgdbClientId")
	if err != nil || clientID == "" {
		return gameMetadata{}, false
	}
	const fields = "fields name,slug,url,first_release_date,cover.url,genres.name;"
	variants := igdbTitleVariants(title)
	queries := make([]string, 0, len(variants)*2)
	for _, variant := range variants {
		searchTerm := strings.ReplaceAll(strings.ReplaceAll(variant, `\`, `\\`), `"`, `\"`)
		if requestedYear != "" {
			if year, parseErr := strconv.Atoi(requestedYear); parseErr == nil && year >= 1 && year <= 9999 {
				start := time.Date(year, time.January, 1, 0, 0, 0, 0, time.UTC).Unix()
				end := time.Date(year+1, time.January, 1, 0, 0, 0, 0, time.UTC).Unix()
				queries = append(queries, fmt.Sprintf(`%s where name ~ *"%s"* & first_release_date >= %d & first_release_date < %d; limit 50;`, fields, searchTerm, start, end))
			}
		}
		queries = append(queries, fmt.Sprintf(`%s where name ~ *"%s"*; limit 50;`, fields, searchTerm))
		queries = append(queries, fmt.Sprintf(`search "%s"; %s limit 50;`, searchTerm, fields))
	}

	var item igdbGameResult
	bestScore := 0.0
	for _, query := range queries {
		if match, score, ok := bestIGDBGame(a.queryIGDBGames(ctx, clientID, token, query), title, requestedYear); ok && score > bestScore {
			item = match
			bestScore = score
			if score == 1 {
				break
			}
		}
	}
	if bestScore == 0 {
		return gameMetadata{}, false
	}
	poster := ""
	if item.Cover != nil {
		poster = item.Cover.URL
		if strings.HasPrefix(poster, "//") {
			poster = "https:" + poster
		}
		poster = strings.Replace(poster, "/t_thumb/", "/t_cover_big/", 1)
	}
	link := item.URL
	if link == "" && item.Slug != "" {
		link = "https://www.igdb.com/games/" + item.Slug
	}
	details := make([]string, 0, 1)
	if len(item.Genres) > 0 {
		genres := make([]string, 0, min(3, len(item.Genres)))
		for _, genre := range item.Genres[:min(3, len(item.Genres))] {
			genres = append(genres, genre.Name)
		}
		details = append(details, strings.Join(genres, ", "))
	}
	return gameMetadata{Poster: poster, Link: link, Detail: strings.Join(details, " · ")}, true
}

func (a *App) searchIGDBWithPrice(ctx context.Context, title, requestedYear string) (gameMetadata, bool) {
	priceCtx, cancelPrice := context.WithCancel(ctx)
	defer cancelPrice()
	priceResult := make(chan string, 1)
	go func() {
		priceResult <- a.searchSteamPrice(priceCtx, title)
	}()
	metadata, ok := a.searchIGDB(ctx, title, requestedYear)
	if !ok {
		return gameMetadata{}, false
	}
	price := <-priceResult
	if price == "" {
		price = "unavailable"
	}
	metadata.Detail = joinTrackingDetails(metadata.Detail, price)
	return metadata, true
}

func (a *App) searchSteamPrice(ctx context.Context, title string) string {
	// Steam does not document this storefront lookup API; treat it as best-effort metadata.
	searchURL := "https://store.steampowered.com/api/storesearch/?term=" + url.QueryEscape(title) + "&l=english&cc=br"
	var search struct {
		Items []struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		} `json:"items"`
	}
	if !a.fetchJSON(ctx, searchURL, &search) {
		return ""
	}
	bestID := 0
	bestScore := 0.0
	for _, item := range search.Items {
		score := titleScore(title, item.Name)
		if item.ID > 0 && score > bestScore {
			bestID = item.ID
			bestScore = score
		}
	}
	if bestID == 0 || bestScore < .85 {
		return ""
	}
	var details map[string]struct {
		Success bool `json:"success"`
		Data    struct {
			IsFree        bool `json:"is_free"`
			PriceOverview *struct {
				FinalFormatted string `json:"final_formatted"`
			} `json:"price_overview"`
		} `json:"data"`
	}
	detailURL := "https://store.steampowered.com/api/appdetails/?appids=" + strconv.Itoa(bestID) + "&cc=br&l=english"
	if !a.fetchJSON(ctx, detailURL, &details) {
		return ""
	}
	item, ok := details[strconv.Itoa(bestID)]
	if !ok || !item.Success {
		return ""
	}
	if item.Data.IsFree {
		return "free"
	}
	if item.Data.PriceOverview == nil {
		return ""
	}
	return strings.TrimSpace(item.Data.PriceOverview.FinalFormatted)
}

func (a *App) searchAnime(ctx context.Context, title string) (string, string, bool) {
	u := "https://kitsu.io/api/edge/anime?filter[text]=" + url.QueryEscape(title) + "&page[limit]=1"
	var result struct {
		Data []struct {
			Attributes struct {
				Episodes *int `json:"episodeCount"`
				Poster   struct {
					Large    string `json:"large"`
					Original string `json:"original"`
					Medium   string `json:"medium"`
				} `json:"posterImage"`
			} `json:"attributes"`
		} `json:"data"`
	}
	request, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
	if request == nil {
		return "", "", false
	}
	request.Header.Set("Accept", "application/vnd.api+json")
	response, err := a.httpClient.Do(request)
	if err != nil {
		return "", "", false
	}
	defer response.Body.Close()
	if response.StatusCode != 200 || json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(&result) != nil || len(result.Data) == 0 {
		return "", "", false
	}
	item := result.Data[0].Attributes
	episodes := ""
	if item.Episodes != nil {
		episodes = strconv.Itoa(*item.Episodes)
	}
	poster := firstNonempty(item.Poster.Large, item.Poster.Original, item.Poster.Medium)
	return episodes, poster, true
}

type movieMetadata struct{ Title, Year, Poster, Genre string }
type tmdbCandidate struct {
	ID         int     `json:"id"`
	Title      string  `json:"title"`
	Original   string  `json:"original_title"`
	Popularity float64 `json:"popularity"`
	Poster     string  `json:"poster_path"`
	Release    string  `json:"release_date"`
}

func tmdbMatch(requested string, item tmdbCandidate) (float64, string) {
	titleScoreValue := titleScore(requested, item.Title)
	originalScore := titleScore(requested, item.Original)
	if originalScore > titleScoreValue {
		return originalScore, item.Original
	}
	return titleScoreValue, item.Title
}

func (a *App) searchMovie(ctx context.Context, input string) (movieMetadata, bool) {
	key, err := a.externalKey(ctx, "TmdbApiKey")
	if err != nil {
		return movieMetadata{}, false
	}
	title, year := parseYear(input)
	var found *tmdbCandidate
	var englishFallback, portugueseFallback *tmdbCandidate
	bestScore := 0.0
	for _, language := range []string{"en-US", "pt-BR"} {
		u := "https://api.themoviedb.org/3/search/movie?api_key=" + url.QueryEscape(key) + "&query=" + url.QueryEscape(title) + "&language=" + language
		if year != "" {
			u += "&year=" + year
		}
		var result struct {
			Results []tmdbCandidate `json:"results"`
		}
		if !a.fetchJSON(ctx, u, &result) {
			continue
		}
		if year != "" {
			filtered := result.Results[:0]
			for _, item := range result.Results {
				if strings.HasPrefix(item.Release, year) {
					filtered = append(filtered, item)
				}
			}
			result.Results = filtered
		}
		if len(result.Results) > 0 {
			fallback := result.Results[0]
			if language == "en-US" {
				englishFallback = &fallback
			} else {
				portugueseFallback = &fallback
			}
		}
		sort.SliceStable(result.Results, func(i, j int) bool {
			scoreI, _ := tmdbMatch(title, result.Results[i])
			scoreJ, _ := tmdbMatch(title, result.Results[j])
			if scoreI == scoreJ {
				return result.Results[i].Popularity > result.Results[j].Popularity
			}
			return scoreI > scoreJ
		})
		for i := range result.Results {
			candidate := result.Results[i]
			score, _ := tmdbMatch(title, candidate)
			if score > bestScore || (score == bestScore && found != nil && candidate.Popularity > found.Popularity) {
				bestScore = score
				found = &candidate
			}
		}
	}
	if found == nil || bestScore < .70 {
		found = englishFallback
		if found == nil {
			found = portugueseFallback
		}
	}
	if found == nil {
		return movieMetadata{}, false
	}
	poster := ""
	if found.Poster != "" {
		poster = "https://image.tmdb.org/t/p/w500" + found.Poster
	}
	genre := ""
	if found.ID > 0 {
		detailURL := "https://api.themoviedb.org/3/movie/" + strconv.Itoa(found.ID) + "?api_key=" + url.QueryEscape(key) + "&language=en-US"
		var details struct {
			Genres []struct {
				Name string `json:"name"`
			} `json:"genres"`
		}
		if a.fetchJSON(ctx, detailURL, &details) {
			genres := make([]string, 0, len(details.Genres))
			for _, item := range details.Genres {
				genres = append(genres, item.Name)
			}
			genre = strings.Join(genres, ", ")
		}
	}
	releaseYear := ""
	if len(found.Release) >= 4 {
		releaseYear = found.Release[:4]
	}
	_, bestTitle := tmdbMatch(title, *found)
	bestTitle = firstNonempty(bestTitle, found.Title, found.Original, title)
	return movieMetadata{bestTitle, releaseYear, poster, genre}, true
}

func (a *App) fetchJSON(ctx context.Context, raw string, destination any) bool {
	request, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil {
		return false
	}
	request.Header.Set("User-Agent", "MediaManager/1.0")
	response, err := a.httpClient.Do(request)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return false
	}
	return json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(destination) == nil
}
func titleScore(requested, candidate string) float64 {
	a, b := strings.Fields(normalizeText(requested)), strings.Fields(normalizeText(candidate))
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	if strings.Join(a, " ") == strings.Join(b, " ") {
		return 1
	}
	setA := map[string]bool{}
	setB := map[string]bool{}
	for _, x := range a {
		setA[x] = true
	}
	for _, x := range b {
		setB[x] = true
	}
	shared := 0
	for x := range setA {
		if setB[x] {
			shared++
		}
	}
	if shared == 0 {
		return 0
	}
	p := float64(shared) / float64(len(setB))
	r := float64(shared) / float64(len(setA))
	return 2 * p * r / (p + r)
}
func normalizeText(value string) string {
	value = norm.NFD.String(strings.ToLower(value))
	var b strings.Builder
	space := true
	for _, r := range value {
		if r >= 0x300 && r <= 0x36f {
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteRune(r)
			space = false
		} else {
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}
func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	result := make([]string, 0, len(values))
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	return result
}
func firstNonempty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

var yearPattern = regexp.MustCompile(`^(.*?)\s+(?:\((\d{4})\)|(\d{4}))$`)

func parseYear(value string) (string, string) {
	match := yearPattern.FindStringSubmatch(strings.TrimSpace(value))
	if match == nil {
		return strings.TrimSpace(value), ""
	}
	year := match[2]
	if year == "" {
		year = match[3]
	}
	return strings.TrimSpace(strings.TrimRight(match[1], " -,:")), year
}

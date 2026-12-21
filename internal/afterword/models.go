package afterword

type Book struct {
	ID                  string   `json:"id"`
	Title               string   `json:"title"`
	Author              string   `json:"author"`
	Year                string   `json:"year"`
	Rating              float64  `json:"rating"`
	DateRead            string   `json:"dateRead"`
	Physical            bool     `json:"physical"`
	Manga               bool     `json:"manga"`
	Tags                []string `json:"tags"`
	Review              string   `json:"review"`
	Cover               string   `json:"cover"`
	Favorite            bool     `json:"favorite"`
	FavoritesConfigured bool     `json:"favoritesConfigured"`
}

type Game struct {
	ID                  string  `json:"id"`
	Title               string  `json:"title"`
	ReleaseYear         string  `json:"releaseYear"`
	Link                string  `json:"link"`
	Hours               string  `json:"hours"`
	Rating              float64 `json:"rating"`
	DatePlayed          string  `json:"datePlayed"`
	Owned               bool    `json:"owned"`
	Review              string  `json:"review"`
	Poster              string  `json:"poster"`
	Favorite            bool    `json:"favorite"`
	FavoritesConfigured bool    `json:"favoritesConfigured"`
}

type Movie struct {
	ID                  string  `json:"id"`
	Title               string  `json:"title"`
	Year                string  `json:"year"`
	Rating              float64 `json:"rating"`
	DateWatched         string  `json:"dateWatched"`
	Cinema              bool    `json:"cinema"`
	Review              string  `json:"review"`
	Poster              string  `json:"poster"`
	Favorite            bool    `json:"favorite"`
	FavoritesConfigured bool    `json:"favoritesConfigured"`
}

type Anime struct {
	ID                  string  `json:"id"`
	Title               string  `json:"title"`
	Episodes            string  `json:"episodes"`
	Rating              float64 `json:"rating"`
	DateWatched         string  `json:"dateWatched"`
	AnimeType           string  `json:"animeType"`
	Manga               bool    `json:"manga"`
	Review              string  `json:"review"`
	Poster              string  `json:"poster"`
	Favorite            bool    `json:"favorite"`
	FavoritesConfigured bool    `json:"favoritesConfigured"`
}

type TrackedMedia struct {
	Category        string `json:"category"`
	MediaID         string `json:"mediaId"`
	Title           string `json:"title"`
	Image           string `json:"image"`
	Detail          string `json:"detail"`
	Manga           bool   `json:"manga"`
	IsCustom        bool   `json:"isCustom"`
	Status          string `json:"status"`
	ProgressCurrent *int   `json:"progressCurrent"`
	ProgressTotal   *int   `json:"progressTotal"`
	UpdatedAt       string `json:"updatedAt"`
}

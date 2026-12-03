// nolint: staticcheck
package db

import "time"

// __OldAlbum is the albums table as it was before it was renamed to folders. the folders/albums
// split migration renames it, so migrations before that one must keep creating this exact shape.
type __OldAlbum struct {
	ID                   int `gorm:"primary_key"`
	CreatedAt            time.Time
	UpdatedAt            time.Time
	ModifiedAt           time.Time
	LeftPath             string   `gorm:"unique_index:idx_album_abs_path"`
	RightPath            string   `gorm:"not null; unique_index:idx_album_abs_path" sql:"default: null"`
	RightPathUDec        string   `sql:"default: null"`
	ParentID             int      `sql:"default: null; type:int REFERENCES albums(id) ON DELETE CASCADE"`
	RootDir              string   `gorm:"unique_index:idx_album_abs_path" sql:"default: null"`
	Genres               []*Genre `gorm:"many2many:album_genres"`
	Cover                string   `sql:"default: null"`
	EmbeddedCoverTrackID *int     `sql:"default: null; type:int REFERENCES tracks(id) ON DELETE SET NULL"`
	TagTitle             string   `sql:"default: null"`
	TagAlbumArtist       string
	TagAlbumArtistCredit string `sql:"default: null"`
	TagTitleUDec         string `sql:"default: null"`
	TagBrainzID          string `sql:"default: null"`
	TagYear              int    `sql:"default: null"`
	TagCompilation       bool   `sql:"default: null"`
	TagReleaseType       string `sql:"default: null"`
	TagVersion           string `sql:"default: null"`
}

func (__OldAlbum) TableName() string { return "albums" }

// __OldTrack is the tracks table as it was before album_id became folder_id. see __OldAlbum.
type __OldTrack struct {
	ID                   int `gorm:"primary_key"`
	CreatedAt            time.Time
	UpdatedAt            time.Time
	Filename             string   `gorm:"not null; unique_index:idx_folder_filename" sql:"default: null"`
	FilenameUDec         string   `sql:"default: null"`
	AlbumID              int      `gorm:"not null; unique_index:idx_folder_filename" sql:"default: null; type:int REFERENCES albums(id) ON DELETE CASCADE"`
	Genres               []*Genre `gorm:"many2many:track_genres"`
	Size                 int      `sql:"default: null"`
	Length               int      `sql:"default: null"`
	Bitrate              int      `sql:"default: null"`
	Channels             int      `sql:"default: null"`
	SampleRate           int      `sql:"default: null"`
	BitDepth             int      `sql:"default: null"`
	Codec                string   `sql:"default: null"`
	Container            string   `sql:"default: null"`
	TagTitle             string   `sql:"default: null"`
	TagTitleUDec         string   `sql:"default: null"`
	TagTrackArtist       string   `sql:"default: null"`
	TagTrackArtistCredit string   `sql:"default: null"`
	TagComposer          string   `sql:"default: null"`
	TagComposerCredit    string   `sql:"default: null"`
	TagTrackNumber       int      `sql:"default: null"`
	TagDiscNumber        int      `sql:"default: null"`
	TagBrainzID          string   `sql:"default: null"`
	TagLyrics            string   `sql:"default: null"`
	TagYear              int      `sql:"default: null"`

	ReplayGainTrackGain float32
	ReplayGainTrackPeak float32
	ReplayGainAlbumGain float32
	ReplayGainAlbumPeak float32

	HasEmbeddedCover bool
}

func (__OldTrack) TableName() string { return "tracks" }

type __OldPlay struct {
	ID      int `gorm:"primary_key"`
	User    *User
	UserID  int       `gorm:"not null; index" sql:"default: null; type:int REFERENCES users(id) ON DELETE CASCADE"`
	AlbumID int       `gorm:"not null; index" sql:"default: null; type:int REFERENCES albums(id) ON DELETE CASCADE"`
	Time    time.Time `sql:"default: null"`
	Count   int
	Length  int
}

func (__OldPlay) TableName() string { return "plays" }

type __OldPlaylist struct {
	ID         int `gorm:"primary_key"`
	CreatedAt  time.Time
	UpdatedAt  time.Time
	User       *User
	UserID     int `sql:"default: null; type:int REFERENCES users(id) ON DELETE CASCADE"`
	Name       string
	Comment    string
	TrackCount int
	Items      string
	IsPublic   bool `sql:"default: null"`
}

func (__OldPlaylist) TableName() string { return "playlists" }

type __OldAlbumArtist struct {
	AlbumID    int    `gorm:"not null; unique_index:idx_album_id_artist_id" sql:"default: null; type:int REFERENCES albums(id) ON DELETE CASCADE"`
	ArtistID   int    `gorm:"not null; unique_index:idx_album_id_artist_id" sql:"default: null; type:int REFERENCES artists(id) ON DELETE CASCADE"`
	CreditedAs string `sql:"default: null"`
}

func (__OldAlbumArtist) TableName() string { return "album_artists" }

type __OldTrackArtist struct {
	TrackID    int    `gorm:"not null; unique_index:idx_track_id_artist_id" sql:"default: null; type:int REFERENCES tracks(id) ON DELETE CASCADE"`
	ArtistID   int    `gorm:"not null; unique_index:idx_track_id_artist_id" sql:"default: null; type:int REFERENCES artists(id) ON DELETE CASCADE"`
	CreditedAs string `sql:"default: null"`
}

func (__OldTrackArtist) TableName() string { return "track_artists" }

type __OldTrackContributor struct {
	TrackID    int    `gorm:"not null; unique_index:idx_track_contributor" sql:"default: null; type:int REFERENCES tracks(id) ON DELETE CASCADE"`
	ArtistID   int    `gorm:"not null; unique_index:idx_track_contributor" sql:"default: null; type:int REFERENCES artists(id) ON DELETE CASCADE"`
	Role       string `gorm:"not null; unique_index:idx_track_contributor" sql:"default: null"`
	CreditedAs string `sql:"default: null"`
}

func (__OldTrackContributor) TableName() string { return "track_contributors" }

type __OldArtistAppearances struct {
	ArtistID int `gorm:"not null; unique_index:idx_artist_id_album_id" sql:"default: null; type:int REFERENCES artists(id) ON DELETE CASCADE"`
	AlbumID  int `gorm:"not null; unique_index:idx_artist_id_album_id" sql:"default: null; type:int REFERENCES albums(id) ON DELETE CASCADE"`
}

func (__OldArtistAppearances) TableName() string { return "artist_appearances" }

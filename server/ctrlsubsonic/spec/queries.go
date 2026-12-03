//nolint:goconst
package spec

import (
	"strings"

	"github.com/jinzhu/gorm"

	"go.senan.xyz/gonic/db"
	"go.senan.xyz/gonic/server/ctrlsubsonic/specid"
)

// Warm avoids a gorm v1 race that can poison the ModelStruct cache for these
// embedded types under concurrent first-time access.
func Warm(dbc *gorm.DB) {
	for _, v := range []any{&ArtistRow{}, &AlbumRow{}, &FolderRow{}, &TrackRow{}, &GenreRow{}} {
		dbc.NewScope(v).GetModelStruct()
	}
}

// Artist

type ArtistRow struct {
	db.Artist
	AlbumCount    int
	Roles         string
	AverageRating float64
	CoverAlbumID  int
}

func (ArtistRow) TableName() string { return "artists" }

func (a *ArtistRow) GetRoles() []string {
	if a.Roles == "" {
		return nil
	}
	return strings.Split(a.Roles, ",")
}

const artistAverageRatingColumn = `(SELECT cast(coalesce(avg(rating), 0)*100 AS INT)/100.0 FROM artist_ratings WHERE artist_id=artists.id) average_rating`

const artistRolesColumn = `(
	SELECT GROUP_CONCAT(role) FROM (
		SELECT role FROM album_credits WHERE artist_id=artists.id
		UNION
		SELECT role FROM track_credits WHERE artist_id=artists.id
	)
) roles`

// cover_album_id is a fallback cover for artists with no lastfm image: prefer their most recent
// album-artist album that has a cover, else any album they're credited on. the album-artist arm
// short-circuits the coalesce so it stays cheap for the (album-artist only) browse lists
const artistCoverAlbumIDColumn = `coalesce(
	(SELECT albums.id FROM albums
		JOIN album_credits ON album_credits.album_id=albums.id
		WHERE album_credits.artist_id=artists.id AND album_credits.role='albumartist' AND albums.cover<>''
		ORDER BY albums.tag_year DESC, albums.id
		LIMIT 1),
	(SELECT albums.id FROM albums WHERE albums.cover<>'' AND albums.id IN (
		SELECT album_id FROM album_credits WHERE artist_id=artists.id
		UNION
		SELECT tracks.album_id FROM track_credits
			JOIN tracks ON tracks.id=track_credits.track_id
			WHERE track_credits.artist_id=artists.id
	)
	ORDER BY albums.tag_year DESC, albums.id
	LIMIT 1)
) cover_album_id`

func ArtistWithRoles(q *gorm.DB) *gorm.DB {
	return q.Select([]string{"artists.*", artistAverageRatingColumn, artistRolesColumn, artistCoverAlbumIDColumn})
}

func ArtistWithRolesAndAlbumCount(q *gorm.DB) *gorm.DB {
	return q.
		Select([]string{"artists.*", "count(album_credits.album_id) album_count", artistAverageRatingColumn, artistRolesColumn, artistCoverAlbumIDColumn}).
		Group("artists.id")
}

func ArtistWithUserData(userID int) func(*gorm.DB) *gorm.DB {
	return func(q *gorm.DB) *gorm.DB {
		return q.
			Preload("ArtistStar", "user_id=?", userID).
			Preload("ArtistRating", "user_id=?", userID)
	}
}

// Album

type AlbumRow struct {
	db.Album
	ChildCount    int
	Duration      int
	PlayCount     float64
	PlayTime      db.ScanTime
	AverageRating float64
}

func (AlbumRow) TableName() string { return "albums" }

const albumAverageRatingColumn = `(SELECT cast(coalesce(avg(rating), 0)*100 AS INT)/100.0 FROM album_ratings WHERE album_id=albums.id) average_rating`

const albumChildCountColumn = `(SELECT count(1) FROM tracks WHERE tracks.album_id=albums.id) child_count`
const albumDurationColumn = `(SELECT coalesce(sum(tracks.length), 0) FROM tracks WHERE tracks.album_id=albums.id) duration`

const albumPlayCountColumn = `(SELECT coalesce(sum(track_plays.count), 0) FROM tracks
	CROSS JOIN track_plays ON track_plays.track_id=tracks.id
	WHERE track_plays.user_id=? AND tracks.album_id=albums.id) play_count`
const albumPlayLengthColumn = `(SELECT sum(track_plays.length) FROM tracks
	CROSS JOIN track_plays ON track_plays.track_id=tracks.id
	WHERE track_plays.user_id=? AND tracks.album_id=albums.id) play_length`
const albumPlayTimeColumn = `(SELECT max(track_plays.time) FROM tracks
	CROSS JOIN track_plays ON track_plays.track_id=tracks.id
	WHERE track_plays.user_id=? AND tracks.album_id=albums.id) play_time`

func AlbumWithUserPlay(userID int) func(*gorm.DB) *gorm.DB {
	return func(q *gorm.DB) *gorm.DB {
		return q.Select([]string{
			"albums.*",
			albumChildCountColumn,
			albumDurationColumn,
			albumPlayCountColumn,
			albumPlayLengthColumn,
			albumPlayTimeColumn,
			albumAverageRatingColumn,
		}, userID, userID, userID)
	}
}

func AlbumWithAlbumArtistCredits(q *gorm.DB) *gorm.DB {
	return q.Preload("Credits", func(q *gorm.DB) *gorm.DB {
		return q.Where("role=?", db.RoleAlbumArtist).Preload("Artist")
	})
}

func AlbumWithUserData(userID int) func(*gorm.DB) *gorm.DB {
	return func(q *gorm.DB) *gorm.DB {
		return q.
			Preload("AlbumStar", "user_id=?", userID).
			Preload("AlbumRating", "user_id=?", userID)
	}
}

// Folder

type FolderRow struct {
	db.Folder
	ChildCount    int
	Duration      int
	PlayCount     float64
	PlayTime      db.ScanTime
	AverageRating float64
	Year          int
	Genre         string
	// a cover for folders without one of their own, see FillFolderCovers
	InheritedCoverID *specid.ID `gorm:"-"`
}

func (FolderRow) TableName() string { return "folders" }

const folderAverageRatingColumn = `(SELECT cast(coalesce(avg(rating), 0)*100 AS INT)/100.0 FROM folder_ratings WHERE folder_id=folders.id) average_rating`

const folderChildCountColumn = `(SELECT count(1) FROM tracks WHERE tracks.folder_id=folders.id) child_count`
const folderChildFolderCountColumn = `(SELECT count(1) FROM folders sub WHERE sub.parent_id=folders.id) child_count`
const folderDurationColumn = `(SELECT coalesce(sum(tracks.length), 0) FROM tracks WHERE tracks.folder_id=folders.id) duration`
const folderYearColumn = `(SELECT coalesce(max(tracks.tag_year), 0) FROM tracks WHERE tracks.folder_id=folders.id) year`
const folderGenreColumn = `(SELECT genres.name FROM tracks
	JOIN track_genres ON track_genres.track_id=tracks.id AND NOT track_genres.inherited
	JOIN genres ON genres.id=track_genres.genre_id
	WHERE tracks.folder_id=folders.id
	GROUP BY genres.id ORDER BY count(1) DESC, genres.name LIMIT 1) genre`

const folderPlayCountColumn = `(SELECT coalesce(sum(track_plays.count), 0) FROM tracks
	CROSS JOIN track_plays ON track_plays.track_id=tracks.id
	WHERE track_plays.user_id=? AND tracks.folder_id=folders.id) play_count`
const folderPlayTimeColumn = `(SELECT max(track_plays.time) FROM tracks
	CROSS JOIN track_plays ON track_plays.track_id=tracks.id
	WHERE track_plays.user_id=? AND tracks.folder_id=folders.id) play_time`

// FolderWithChildFolderCounts counts subfolders instead of tracks, for folders shown as artists.
func FolderWithChildFolderCounts(q *gorm.DB) *gorm.DB {
	return q.Select([]string{"folders.*", folderChildFolderCountColumn, folderAverageRatingColumn})
}

func FolderWithUserPlay(userID int) func(*gorm.DB) *gorm.DB {
	return func(q *gorm.DB) *gorm.DB {
		return q.Select([]string{
			"folders.*",
			folderChildCountColumn,
			folderDurationColumn,
			folderPlayCountColumn,
			folderPlayTimeColumn,
			folderAverageRatingColumn,
			folderYearColumn,
			folderGenreColumn,
		}, userID, userID)
	}
}

func FolderWithUserData(userID int) func(*gorm.DB) *gorm.DB {
	return func(q *gorm.DB) *gorm.DB {
		return q.
			Preload("FolderStar", "user_id=?", userID).
			Preload("FolderRating", "user_id=?", userID)
	}
}

// WithFolderPlayStats is the folder version of WithAlbumPlayStats.
func WithFolderPlayStats(userID int) func(*gorm.DB) *gorm.DB {
	return func(q *gorm.DB) *gorm.DB {
		return q.Joins(`JOIN (
			SELECT t.folder_id,
				sum(track_plays.count) play_count,
				sum(track_plays.length) play_length,
				max(track_plays.time) play_time
			FROM track_plays
			JOIN tracks t ON t.id=track_plays.track_id
			WHERE track_plays.user_id=?
			GROUP BY t.folder_id
		) folder_plays ON folder_plays.folder_id=folders.id`, userID)
	}
}

func WithFolderRootDir(rootDir string) func(*gorm.DB) *gorm.DB {
	return func(q *gorm.DB) *gorm.DB {
		if rootDir == "" {
			return q
		}
		return q.Where("folders.root_dir=?", rootDir)
	}
}

// FolderHasTracks limits a folder query to folders that directly hold tracks, which are the
// folders the browse by folder album lists show.
func FolderHasTracks(q *gorm.DB) *gorm.DB {
	return q.Where("EXISTS (SELECT 1 FROM tracks WHERE tracks.folder_id=folders.id)")
}

// Track

type TrackRow struct {
	db.Track
	AverageRating float64
}

func (TrackRow) TableName() string { return "tracks" }

const trackAverageRatingColumn = `(SELECT cast(coalesce(avg(rating), 0)*100 AS INT)/100.0 FROM track_ratings WHERE track_id=tracks.id) average_rating`

func TrackWithAverageRating(q *gorm.DB) *gorm.DB {
	return q.Select([]string{"tracks.*", trackAverageRatingColumn})
}

func TrackWithArtistCredits(q *gorm.DB) *gorm.DB {
	return q.Preload("Credits", func(q *gorm.DB) *gorm.DB {
		return q.Where("role=?", db.RoleArtist).Preload("Artist")
	})
}

// TrackWithFolder loads the track's folder, which AbsPath and RelPath need.
func TrackWithFolder(q *gorm.DB) *gorm.DB {
	return q.Preload("Folder")
}

func TrackWithAlbumArtistCredits(q *gorm.DB) *gorm.DB {
	return q.Preload("Album.Credits", func(q *gorm.DB) *gorm.DB {
		return q.Where("role=?", db.RoleAlbumArtist).Preload("Artist")
	})
}

func TrackWithUserData(userID int) func(*gorm.DB) *gorm.DB {
	return func(q *gorm.DB) *gorm.DB {
		return q.
			Preload("TrackStar", "user_id=?", userID).
			Preload("TrackRating", "user_id=?", userID)
	}
}

// Genre

type GenreRow struct {
	db.Genre
	AlbumCount int
	TrackCount int
}

func (GenreRow) TableName() string { return "genres" }

func GenreWithCounts(q *gorm.DB) *gorm.DB {
	return q.Select([]string{
		"genres.*",
		"(SELECT count(1) FROM album_genres WHERE genre_id=genres.id) album_count",
		"(SELECT count(1) FROM track_genres WHERE genre_id=genres.id) track_count",
	}).
		Group("genres.id")
}

// Shared

// WithAlbumRootDir limits an album query to albums with a track under the music path rootDir.
func WithAlbumRootDir(rootDir string) func(*gorm.DB) *gorm.DB {
	return func(q *gorm.DB) *gorm.DB {
		if rootDir == "" {
			return q
		}
		return q.Where(`albums.id IN (
			SELECT tracks.album_id FROM tracks
			JOIN folders ON folders.id=tracks.folder_id
			WHERE folders.root_dir=? AND tracks.album_id IS NOT NULL)`, rootDir)
	}
}

// WithTrackRootDir limits a track query to tracks under the music path rootDir.
func WithTrackRootDir(rootDir string) func(*gorm.DB) *gorm.DB {
	return func(q *gorm.DB) *gorm.DB {
		if rootDir == "" {
			return q
		}
		return q.Where("tracks.folder_id IN (SELECT id FROM folders WHERE root_dir=?)", rootDir)
	}
}

// WithAlbumPlayStats exposes play_count, play_length, and play_time to a grouped query's HAVING
// and ORDER BY. it restricts the query to albums the user has played, and aggregates all of them,
// so it belongs on the paging query of FindAlbumPage and nowhere else.
func WithAlbumPlayStats(userID int) func(*gorm.DB) *gorm.DB {
	return func(q *gorm.DB) *gorm.DB {
		return q.Joins(`JOIN (
			SELECT t.album_id,
				sum(track_plays.count) play_count,
				sum(track_plays.length) play_length,
				max(track_plays.time) play_time
			FROM track_plays
			JOIN tracks t ON t.id=track_plays.track_id
			WHERE track_plays.user_id=?
			GROUP BY t.album_id
		) album_plays ON album_plays.album_id=albums.id`, userID)
	}
}

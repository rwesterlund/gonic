package scanner

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/jinzhu/gorm"
	"github.com/rainycape/unidecode"

	"go.senan.xyz/gonic/db"
	"go.senan.xyz/gonic/tags"
	"go.senan.xyz/wrtag/tags/normtag"
)

// albums are grouped from each track's own tags, across folders and music paths, so an album
// split over CD1/ and CD2/ is one album, and a folder of loose tracks from many albums is many.
//
// tracks with a release MBID are grouped by it. other tracks are grouped by album artist and
// album title, normalised the same way as the *UDec search columns, and case folded: the tag key.
// a track without an MBID joins an MBID album with its tag key when there's exactly one, and a new
// MBID album takes over the plain album with its tag key, so an album where only some tracks have
// the MBID stays whole, whatever order the tracks are scanned in. the album artist falls back to
// the track artist, and a compilation with no album artist tag is credited to "Various Artists",
// so it isn't split up by track artist. a track with no album title and no release MBID isn't in
// an album.

const variousArtists = "Various Artists"

type albumTags struct {
	title                string
	artist, artistCredit string
	brainzID             string
	compilation          bool
	variousArtists       bool // a compilation without an album artist tag
}

func readAlbumTags(trags tags.Tags) albumTags {
	var a albumTags
	// not tags.Read, which falls back to "Unknown Album"
	a.title = strings.TrimSpace(normtag.Get(trags, normtag.Album))
	a.brainzID = strings.TrimSpace(normtag.Get(trags, normtag.MusicBrainzReleaseID))
	a.compilation = tags.ParseBool(normtag.Get(trags, normtag.Compilation))
	a.artist, a.artistCredit = tags.Read(trags, tags.AlbumArtist)

	hasAlbumArtist := normtag.Get(trags, normtag.AlbumArtist) != "" || len(normtag.Values(trags, normtag.AlbumArtists)) > 0
	if a.compilation && !hasAlbumArtist {
		a.artist, a.artistCredit, a.variousArtists = variousArtists, "", true
	}
	return a
}

// tagKey returns "" for a track without an album title.
func (a albumTags) tagKey() string {
	if a.title == "" {
		return ""
	}
	return normGroupKey(a.artist) + "" + normGroupKey(a.title)
}

func normGroupKey(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(unidecode.Unidecode(s))), " ")
}

const (
	groupKeyMBID = "mbid:"
	groupKeyTag  = "tag:"
)

// populateAlbumForTags finds or creates the album for a track's album tags, see the grouping rules
// above. its fields are filled in later by refreshAlbums. returns nil for a track not in an album.
func populateAlbumForTags(tx *db.DB, a albumTags) (*int, error) {
	tagKey := a.tagKey()

	if a.brainzID != "" {
		groupKey := groupKeyMBID + strings.ToLower(a.brainzID)
		var album db.Album
		if err := tx.Where("group_key=?", groupKey).First(&album).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("find album by mbid: %w", err)
		}
		if album.ID != 0 {
			return &album.ID, nil
		}
		if tagKey != "" {
			// take over the plain album with the same tag key, which holds this release's tracks
			// that have no MBID. unless another release already has the tag key, since then we
			// can't tell which one they belong to
			var others int
			if err := tx.Model(db.Album{}).Where("tag_key=? AND group_key LIKE ?", tagKey, groupKeyMBID+"%").Count(&others).Error; err != nil {
				return nil, fmt.Errorf("count albums by tag key: %w", err)
			}
			if others == 0 {
				var plain db.Album
				if err := tx.Where("group_key=?", groupKeyTag+tagKey).First(&plain).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
					return nil, fmt.Errorf("find plain album: %w", err)
				}
				if plain.ID != 0 {
					if err := tx.Model(&plain).UpdateColumn("group_key", groupKey).Error; err != nil {
						return nil, fmt.Errorf("take over plain album: %w", err)
					}
					return &plain.ID, nil
				}
			}
		}
		album = db.Album{GroupKey: groupKey, TagKey: tagKey}
		if err := tx.Create(&album).Error; err != nil {
			return nil, fmt.Errorf("create album: %w", err)
		}
		return &album.ID, nil
	}

	if tagKey == "" {
		return nil, nil
	}

	// join the one album with this tag key, MBID or not
	var ids []int
	if err := tx.Model(db.Album{}).Where("tag_key=?", tagKey).Limit(2).Pluck("id", &ids).Error; err != nil {
		return nil, fmt.Errorf("find albums by tag key: %w", err)
	}
	if len(ids) == 1 {
		return &ids[0], nil
	}

	var album db.Album
	if err := tx.Where(db.Album{GroupKey: groupKeyTag + tagKey}).Attrs(db.Album{TagKey: tagKey}).FirstOrCreate(&album).Error; err != nil {
		return nil, fmt.Errorf("find or create album: %w", err)
	}
	return &album.ID, nil
}

// refreshAlbums recomputes the albums that had tracks added, changed, moved, or removed during the
// scan, and removes the ones left without tracks.
func (s *Scanner) refreshAlbums(st *State) error {
	start := time.Now()
	defer func() {
		log.Printf("finished refresh albums in %s, %d refreshed", durSince(start), st.AlbumsRefreshed())
	}()

	ids := make([]int64, 0, len(st.dirtyAlbums))
	for id := range st.dirtyAlbums {
		ids = append(ids, int64(id))
	}
	slices.Sort(ids)

	return s.db.TransactionChunked(ids, func(tx *db.DB, chunk []int64) error {
		for _, id := range chunk {
			removed, err := refreshAlbum(tx, int(id))
			if err != nil {
				return fmt.Errorf("refresh album %d: %w", id, err)
			}
			if removed {
				st.albumsMissing++
				continue
			}
			st.albumsRefreshed++
		}
		return nil
	})
}

// refreshAlbum aggregates an album's fields from all of its tracks:
//
//   - title, the most common one, release type, version, MBID, and album artist display: from the
//     first track, by disc, track number, and file name, that has a value
//   - compilation: if any track says so
//   - year: the most common non zero year, the earliest on a tie
//   - album artists, genres, and labels: the union over the tracks
//   - disc titles: the first one found for each disc
//   - created: the earliest track; modified: the most recently updated track
//   - embedded cover: the first track that has one
//   - cover: from the folder with most of the album's tracks, of those that have a cover file
func refreshAlbum(tx *db.DB, albumID int) (removed bool, err error) {
	var tracks []*db.Track
	if err := tx.Where("album_id=?", albumID).Order("tag_disc_number, tag_track_number, filename, id").Find(&tracks).Error; err != nil {
		return false, fmt.Errorf("find tracks: %w", err)
	}
	if len(tracks) == 0 {
		if err := tx.Where("id=?", albumID).Delete(db.Album{}).Error; err != nil {
			return false, fmt.Errorf("delete album: %w", err)
		}
		return true, nil
	}

	var album db.Album
	if err := tx.First(&album, albumID).Error; err != nil {
		return false, fmt.Errorf("find album: %w", err)
	}

	titles := make([]string, 0, len(tracks))
	years := make([]int, 0, len(tracks))
	for _, t := range tracks {
		titles = append(titles, t.TagAlbum)
		years = append(years, t.TagYear)
	}

	first := func(get func(*db.Track) string) string {
		for _, t := range tracks {
			if v := get(t); v != "" {
				return v
			}
		}
		return ""
	}

	album.TagTitle = cmp.Or(mostCommon(titles), tags.AlbumTitle.Fallback)
	album.TagTitleUDec = decoded(album.TagTitle)
	album.TagAlbumArtist = first(func(t *db.Track) string { return t.TagAlbumArtist })
	album.TagAlbumArtistCredit = first(func(t *db.Track) string { return t.TagAlbumArtistCredit })
	album.TagBrainzID = first(func(t *db.Track) string { return t.TagAlbumBrainzID })
	album.TagReleaseType = first(func(t *db.Track) string { return t.TagReleaseType })
	album.TagVersion = first(func(t *db.Track) string { return t.TagAlbumVersion })
	album.TagCompilation = slices.ContainsFunc(tracks, func(t *db.Track) bool { return t.TagCompilation })
	album.TagYear = mostCommonYear(years)

	album.CreatedAt, album.ModifiedAt = tracks[0].CreatedAt, tracks[0].UpdatedAt
	album.EmbeddedCoverTrackID = nil
	for _, t := range tracks {
		if t.CreatedAt.Before(album.CreatedAt) {
			album.CreatedAt = t.CreatedAt
		}
		if t.UpdatedAt.After(album.ModifiedAt) {
			album.ModifiedAt = t.UpdatedAt
		}
		if t.HasEmbeddedCover && album.EmbeddedCoverTrackID == nil {
			album.EmbeddedCoverTrackID = &t.ID
		}
	}

	var cover struct {
		ID    int
		Cover string
	}
	err = tx.Raw(`
		SELECT folders.id, folders.cover FROM tracks
		JOIN folders ON folders.id=tracks.folder_id
		WHERE tracks.album_id=? AND folders.cover<>''
		GROUP BY folders.id
		ORDER BY count(1) DESC, folders.id
		LIMIT 1`, albumID).
		Scan(&cover).
		Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return false, fmt.Errorf("find cover folder: %w", err)
	}
	album.Cover, album.CoverFolderID = "", nil
	if cover.ID != 0 {
		album.Cover, album.CoverFolderID = cover.Cover, &cover.ID
	}

	// gorm's Save sets updated_at itself, and would also save created_at from the struct
	if err := tx.Save(&album).Error; err != nil {
		return false, fmt.Errorf("save album: %w", err)
	}

	for _, step := range []struct {
		name string
		sql  string
	}{
		{"delete credits", `DELETE FROM album_credits WHERE album_id=?`},
		{"insert credits", `INSERT OR IGNORE INTO album_credits (album_id, artist_id, role, credited_as)
			SELECT tracks.album_id, track_credits.artist_id, track_credits.role, max(track_credits.credited_as)
			FROM track_credits
			JOIN tracks ON tracks.id=track_credits.track_id
			WHERE tracks.album_id=? AND track_credits.role='` + db.RoleAlbumArtist + `'
			GROUP BY track_credits.artist_id
			ORDER BY min(track_credits.rowid)`},
		{"delete genres", `DELETE FROM album_genres WHERE album_id=?`},
		// inserted most common direct genre first, inherited genres last
		{"insert genres", `INSERT OR IGNORE INTO album_genres (album_id, genre_id, inherited)
			SELECT tracks.album_id, track_genres.genre_id, min(track_genres.inherited)
			FROM track_genres
			JOIN tracks ON tracks.id=track_genres.track_id
			WHERE tracks.album_id=?
			GROUP BY track_genres.genre_id
			ORDER BY min(track_genres.inherited), count(1) DESC, min(track_genres.rowid)`},
		{"delete labels", `DELETE FROM album_labels WHERE album_id=?`},
		{"insert labels", `INSERT OR IGNORE INTO album_labels (album_id, label)
			SELECT tracks.album_id, track_labels.label
			FROM track_labels
			JOIN tracks ON tracks.id=track_labels.track_id
			WHERE tracks.album_id=?
			GROUP BY track_labels.label
			ORDER BY min(track_labels.rowid)`},
		{"delete disc titles", `DELETE FROM album_disc_titles WHERE album_id=?`},
	} {
		if err := tx.Exec(step.sql, albumID).Error; err != nil {
			return false, fmt.Errorf("%s: %w", step.name, err)
		}
	}

	discTitles := map[int]string{}
	for _, t := range tracks {
		disc := cmp.Or(t.TagDiscNumber, 1)
		if _, ok := discTitles[disc]; !ok && t.TagDiscSubtitle != "" {
			discTitles[disc] = t.TagDiscSubtitle
		}
	}
	for disc, title := range discTitles {
		if err := tx.Create(&db.AlbumDiscTitle{AlbumID: albumID, DiscNumber: disc, Title: title}).Error; err != nil {
			return false, fmt.Errorf("create disc title: %w", err)
		}
	}
	return false, nil
}

// mostCommon returns the most common non empty value, the first one seen on a tie.
func mostCommon(values []string) string {
	counts := map[string]int{}
	var best string
	for _, v := range values {
		if v == "" {
			continue
		}
		counts[v]++
		if counts[v] > counts[best] {
			best = v
		}
	}
	return best
}

// mostCommonYear returns the most common non zero year, the earliest on a tie.
func mostCommonYear(years []int) int {
	counts := map[int]int{}
	var best int
	for _, y := range years {
		if y == 0 {
			continue
		}
		counts[y]++
		if c, bc := counts[y], counts[best]; c > bc || (c == bc && y < best) {
			best = y
		}
	}
	return best
}

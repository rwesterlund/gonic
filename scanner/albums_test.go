//nolint:goconst
package scanner_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.senan.xyz/gonic/db"
	"go.senan.xyz/gonic/mockfs"
	"go.senan.xyz/wrtag/tags/normtag"
)

// these cover albums being grouped from each track's own tags, independent of folders

type trackTags struct {
	artist, albumArtist, album, title, mbid string
	disc, discSubtitle, date, genre, label  string
	compilation, embeddedCover              bool
}

func setTrack(m *mockfs.MockFS, path string, tt trackTags) {
	m.SetTrack(path, func(info *mockfs.TagInfo) {
		set := func(k, v string) {
			if v != "" {
				normtag.Set(info.Tags, k, v)
			} else {
				delete(info.Tags, k)
			}
		}
		set(normtag.Artist, tt.artist)
		set(normtag.AlbumArtist, tt.albumArtist)
		set(normtag.Album, tt.album)
		set(normtag.Title, tt.title)
		set(normtag.MusicBrainzReleaseID, tt.mbid)
		set(normtag.Genre, tt.genre)
		set(normtag.Label, tt.label)
		set("DISCSUBTITLE", tt.discSubtitle)
		if tt.disc != "" {
			set(normtag.DiscNumber, tt.disc)
		}
		if tt.date != "" {
			set(normtag.Date, tt.date)
		}
		if tt.compilation {
			set(normtag.Compilation, "1")
		}
		info.HasCover = tt.embeddedCover
	})
}

type albumSummary struct {
	Title, AlbumArtist string
	Tracks             int
}

func albumSummaries(t *testing.T, m *mockfs.MockFS) []albumSummary {
	t.Helper()
	var out []albumSummary
	require.NoError(t, m.DB().
		Table("albums").
		Select("albums.tag_title title, albums.tag_album_artist album_artist, (SELECT count(1) FROM tracks WHERE tracks.album_id=albums.id) tracks").
		Order("albums.tag_title, albums.tag_album_artist").
		Scan(&out).
		Error)
	return out
}

func folderTrackCount(t *testing.T, m *mockfs.MockFS, rightPath string) int {
	t.Helper()
	var n int
	require.NoError(t, m.DB().
		Model(db.Track{}).
		Joins("JOIN folders ON folders.id=tracks.folder_id").
		Where("folders.right_path=?", rightPath).
		Count(&n).
		Error)
	return n
}

func albumArtistNames(t *testing.T, m *mockfs.MockFS) []string {
	t.Helper()
	var names []string
	require.NoError(t, m.DB().
		Model(db.Artist{}).
		Joins("JOIN album_credits ON album_credits.artist_id=artists.id AND album_credits.role=?", db.RoleAlbumArtist).
		Group("artists.id").
		Order("artists.name").
		Pluck("artists.name", &names).
		Error)
	return names
}

// a genre folder holds loose tracks from many artists and albums
func TestGenreFolderLooseTracks(t *testing.T) {
	t.Parallel()
	m := mockfs.New(t)

	setTrack(m, "Jazz/01.flac", trackTags{artist: "Coltrane", album: "Blue Train", title: "Blue Train"})
	setTrack(m, "Jazz/02.flac", trackTags{artist: "Coltrane", album: "Blue Train", title: "Moment's Notice"})
	setTrack(m, "Jazz/03.flac", trackTags{artist: "Coltrane", album: "Giant Steps", title: "Giant Steps"})
	setTrack(m, "Jazz/04.flac", trackTags{artist: "Davis", album: "Kind of Blue", title: "So What"})
	setTrack(m, "Jazz/05.flac", trackTags{artist: "Monk", album: "Monk's Dream", title: "Bye-Ya"})
	setTrack(m, "Jazz/06.flac", trackTags{artist: "Evans", album: "Waltz for Debby", title: "Waltz for Debby"})
	m.ScanAndClean()

	assert.Equal(t, []albumSummary{
		{"Blue Train", "Coltrane", 2},
		{"Giant Steps", "Coltrane", 1},
		{"Kind of Blue", "Davis", 1},
		{"Monk's Dream", "Monk", 1},
		{"Waltz for Debby", "Evans", 1},
	}, albumSummaries(t, m))
	assert.Equal(t, []string{"Coltrane", "Davis", "Evans", "Monk"}, albumArtistNames(t, m))
	assert.Equal(t, 6, folderTrackCount(t, m, "Jazz"))
}

// a collection folder holds albums as subfolders, or albums as loose tracks
func TestCollectionFolders(t *testing.T) {
	t.Parallel()
	m := mockfs.New(t)

	setTrack(m, "Soundtracks/Alien/01.flac", trackTags{artist: "Goldsmith", album: "Alien", title: "Main Title"})
	setTrack(m, "Soundtracks/Alien/02.flac", trackTags{artist: "Goldsmith", album: "Alien", title: "Hyper Sleep"})
	setTrack(m, "Soundtracks/Blade Runner/01.flac", trackTags{artist: "Vangelis", album: "Blade Runner", title: "Main Titles"})
	setTrack(m, "Singles/a.flac", trackTags{artist: "A", album: "Single A", title: "a"})
	setTrack(m, "Singles/b.flac", trackTags{artist: "B", album: "Single B", title: "b"})
	setTrack(m, "Singles/c.flac", trackTags{artist: "C", album: "Single C", title: "c"})
	m.ScanAndClean()

	assert.Equal(t, []albumSummary{
		{"Alien", "Goldsmith", 2},
		{"Blade Runner", "Vangelis", 1},
		{"Single A", "A", 1},
		{"Single B", "B", 1},
		{"Single C", "C", 1},
	}, albumSummaries(t, m))
	assert.Equal(t, 0, folderTrackCount(t, m, "Soundtracks"))
	assert.Equal(t, 3, folderTrackCount(t, m, "Singles"))
}

// an album split over disc folders is one album
func TestSplitAlbumDiscFolders(t *testing.T) {
	t.Parallel()
	m := mockfs.New(t)

	setTrack(m, "Artist/Album/CD1/01.flac", trackTags{artist: "Artist", album: "Album", title: "one", disc: "1", discSubtitle: "First"})
	setTrack(m, "Artist/Album/CD1/02.flac", trackTags{artist: "Artist", album: "Album", title: "two", disc: "1"})
	setTrack(m, "Artist/Album/CD2/01.flac", trackTags{artist: "Artist", album: "Album", title: "three", disc: "2", discSubtitle: "Second"})
	m.AddCover("Artist/Album/CD1/cover.jpg")
	m.ScanAndClean()

	assert.Equal(t, []albumSummary{{"Album", "Artist", 3}}, albumSummaries(t, m))
	assert.Equal(t, 2, folderTrackCount(t, m, "CD1"))
	assert.Equal(t, 1, folderTrackCount(t, m, "CD2"))

	var album db.Album
	require.NoError(t, m.DB().Preload("DiscTitles").First(&album).Error)
	discTitles := map[int]string{}
	for _, dt := range album.DiscTitles {
		discTitles[dt.DiscNumber] = dt.Title
	}
	assert.Equal(t, map[int]string{1: "First", 2: "Second"}, discTitles)
	assert.Equal(t, "cover.jpg", album.Cover) // from the disc folder that has one

	var discs []int
	require.NoError(t, m.DB().Model(db.Track{}).Where("album_id=?", album.ID).Order("tag_disc_number").Pluck("tag_disc_number", &discs).Error)
	assert.Equal(t, []int{1, 1, 2}, discs)
}

func TestAlbumGroupedByMBID(t *testing.T) {
	t.Parallel()

	const mbid = "11111111-1111-1111-1111-111111111111"

	t.Run("titles differ", func(t *testing.T) {
		t.Parallel()
		m := mockfs.New(t)
		setTrack(m, "a/01.flac", trackTags{artist: "Artist", album: "Album", title: "one", mbid: mbid})
		setTrack(m, "a/02.flac", trackTags{artist: "Artist", album: "Album", title: "two", mbid: mbid})
		setTrack(m, "b/03.flac", trackTags{artist: "Artist", album: "Album (Remastered)", title: "three", mbid: mbid})
		m.ScanAndClean()
		assert.Equal(t, []albumSummary{{"Album", "Artist", 3}}, albumSummaries(t, m)) // the most common title
	})

	t.Run("same title different mbids", func(t *testing.T) {
		t.Parallel()
		m := mockfs.New(t)
		setTrack(m, "a/01.flac", trackTags{artist: "Artist", album: "Album", title: "one", mbid: mbid})
		setTrack(m, "b/01.flac", trackTags{artist: "Artist", album: "Album", title: "one", mbid: "22222222-2222-2222-2222-222222222222"})
		m.ScanAndClean()
		assert.Equal(t, []albumSummary{{"Album", "Artist", 1}, {"Album", "Artist", 1}}, albumSummaries(t, m))
	})

	// only some of an album's tracks have the mbid, whichever is scanned first
	for _, tc := range []struct{ name, withMBID, withoutMBID string }{
		{"mbid first", "x/a/01.flac", "x/b/02.flac"},
		{"mbid last", "x/b/01.flac", "x/a/02.flac"},
	} {
		t.Run("partial "+tc.name, func(t *testing.T) {
			t.Parallel()
			m := mockfs.New(t)
			setTrack(m, tc.withMBID, trackTags{artist: "Artist", album: "Album", title: "one", mbid: mbid})
			setTrack(m, tc.withoutMBID, trackTags{artist: "Artist", album: "album", title: "two"}) // normalised to match
			m.ScanAndClean()
			assert.Equal(t, []albumSummary{{"Album", "Artist", 2}}, albumSummaries(t, m))

			var album db.Album
			require.NoError(t, m.DB().First(&album).Error)
			assert.Equal(t, mbid, album.TagBrainzID)
		})
	}
}

func TestTrackWithoutAlbumTag(t *testing.T) {
	t.Parallel()
	m := mockfs.New(t)

	setTrack(m, "Misc/untagged.flac", trackTags{artist: "Someone", title: "a song"})
	setTrack(m, "Misc/tagged.flac", trackTags{artist: "Someone", album: "Album", title: "another"})
	m.ScanAndClean()

	assert.Equal(t, []albumSummary{{"Album", "Someone", 1}}, albumSummaries(t, m))
	assert.Equal(t, 2, folderTrackCount(t, m, "Misc"))

	var track db.Track
	require.NoError(t, m.DB().Where("filename=?", "untagged.flac").First(&track).Error)
	assert.Nil(t, track.AlbumID)
	assert.Equal(t, "", track.TagAlbum)
}

func TestRetagMovesTrackBetweenAlbums(t *testing.T) {
	t.Parallel()
	m := mockfs.New(t)

	setTrack(m, "f/01.flac", trackTags{artist: "Artist", album: "First", title: "one", genre: "Rock", date: "2001-01-01"})
	setTrack(m, "f/02.flac", trackTags{artist: "Artist", album: "First", title: "two", genre: "Pop", date: "2001-01-01"})
	setTrack(m, "f/03.flac", trackTags{artist: "Artist", album: "Second", title: "three", genre: "Jazz", date: "2005-01-01"})
	m.ScanAndClean()

	assert.Equal(t, []albumSummary{{"First", "Artist", 2}, {"Second", "Artist", 1}}, albumSummaries(t, m))

	// moving a track recomputes both albums
	setTrack(m, "f/02.flac", trackTags{artist: "Artist", album: "Second", title: "two", genre: "Pop", date: "2005-01-01"})
	m.ScanAndClean()

	assert.Equal(t, []albumSummary{{"First", "Artist", 1}, {"Second", "Artist", 2}}, albumSummaries(t, m))
	var first, second db.Album
	require.NoError(t, m.DB().Preload("Genres").Where("tag_title=?", "First").First(&first).Error)
	require.NoError(t, m.DB().Preload("Genres").Where("tag_title=?", "Second").First(&second).Error)
	assert.Equal(t, []string{"Rock"}, genreStrings(first))
	assert.ElementsMatch(t, []string{"Jazz", "Pop"}, genreStrings(second))

	// removing an album's last track removes the album
	m.RemoveAll("f/01.flac")
	m.ScanAndClean()
	assert.Equal(t, []albumSummary{{"Second", "Artist", 2}}, albumSummaries(t, m))
}

func TestAlbumAggregates(t *testing.T) {
	t.Parallel()
	m := mockfs.New(t)

	setTrack(m, "a/01.flac", trackTags{artist: "Artist", album: "Album", title: "one", date: "2003-01-01", genre: "Rock", label: "Label A"})
	setTrack(m, "a/02.flac", trackTags{artist: "Artist", album: "Album", title: "two", date: "2001-01-01", genre: "Pop", embeddedCover: true})
	setTrack(m, "a/03.flac", trackTags{artist: "Artist", album: "Album", title: "three", date: "2003-01-01", genre: "Rock", label: "Label B"})
	m.ScanAndClean()

	var album db.Album
	require.NoError(t, m.DB().Preload("Genres").Preload("Labels").First(&album).Error)
	assert.Equal(t, 2003, album.TagYear) // the most common year
	assert.Equal(t, []string{"Rock", "Pop"}, genreStrings(album))
	var labels []string
	for _, l := range album.Labels {
		labels = append(labels, l.Label)
	}
	assert.ElementsMatch(t, []string{"Label A", "Label B"}, labels)

	var coverTrack db.Track
	require.NoError(t, m.DB().Where("filename=?", "02.flac").First(&coverTrack).Error)
	require.NotNil(t, album.EmbeddedCoverTrackID)
	assert.Equal(t, coverTrack.ID, *album.EmbeddedCoverTrackID)

	var folder db.Folder
	require.NoError(t, m.DB().Where("right_path=?", "a").First(&folder).Error)
	require.NotNil(t, folder.EmbeddedCoverTrackID) // the folder has its own embedded cover too
	assert.Equal(t, coverTrack.ID, *folder.EmbeddedCoverTrackID)
}

// the album takes its cover from the folder with most of its tracks, of those with a cover
func TestAlbumCoverFolder(t *testing.T) {
	t.Parallel()
	m := mockfs.New(t)

	setTrack(m, "few/01.flac", trackTags{artist: "Artist", album: "Album", title: "one"})
	setTrack(m, "many/02.flac", trackTags{artist: "Artist", album: "Album", title: "two"})
	setTrack(m, "many/03.flac", trackTags{artist: "Artist", album: "Album", title: "three"})
	m.AddCover("few/cover.jpg")
	m.AddCover("many/folder.png")
	m.ScanAndClean()

	var album db.Album
	require.NoError(t, m.DB().Preload("CoverFolder").First(&album).Error)
	require.NotNil(t, album.CoverFolder)
	assert.Equal(t, "many", album.CoverFolder.RightPath)
	assert.Equal(t, "folder.png", album.Cover)
}

// tracks right in a music path are scanned into its root folder
func TestRootFolderTracks(t *testing.T) {
	t.Parallel()
	m := mockfs.New(t)

	setTrack(m, "loose.flac", trackTags{artist: "Artist", album: "Album", title: "loose"})
	setTrack(m, "sub/inner.flac", trackTags{artist: "Artist", album: "Album", title: "inner"})
	m.ScanAndClean()

	var root db.Folder
	require.NoError(t, m.DB().Where("parent_id IS NULL").First(&root).Error)
	assert.Equal(t, ".", root.RightPath)

	var track db.Track
	require.NoError(t, m.DB().Preload("Folder").Where("filename=?", "loose.flac").First(&track).Error)
	assert.Equal(t, root.ID, track.FolderID)
	assert.Equal(t, "loose.flac", track.RelPath())

	assert.Equal(t, []albumSummary{{"Album", "Artist", 2}}, albumSummaries(t, m))

	// a second scan leaves the root's parent NULL
	m.AddCover("cover.jpg")
	m.ScanAndClean()
	var roots int
	require.NoError(t, m.DB().Model(db.Folder{}).Where("parent_id IS NULL").Count(&roots).Error)
	assert.Equal(t, 1, roots)
}

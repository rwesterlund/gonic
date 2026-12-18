//nolint:goconst
package spec

import (
	"cmp"
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jinzhu/gorm"

	"go.senan.xyz/gonic/db"
	"go.senan.xyz/gonic/server/ctrlsubsonic/specid"
)

func LoadTrackByFolder(userID int) func(*gorm.DB) *gorm.DB {
	return func(q *gorm.DB) *gorm.DB {
		return q.
			Scopes(TrackWithAverageRating, TrackWithArtistCredits, TrackWithFolder, TrackWithUserData(userID)).
			Preload("Album").
			Preload("Genres").
			Preload("ISRCs").
			Preload("Play", "user_id=?", userID)
	}
}

// LoadFolder loads a folder row as used by the browse by folder endpoints, where a folder
// stands in for an artist, an album, or a directory.
func LoadFolder(userID int) func(*gorm.DB) *gorm.DB {
	return func(q *gorm.DB) *gorm.DB {
		return q.
			Scopes(FolderWithUserPlay(userID), FolderWithUserData(userID)).
			Preload("Parent")
	}
}

// FillFolderCovers sets InheritedCoverID for folders without a cover of their own, from the first
// folder under them that has one, so that folders of folders aren't shown bare. a cover file is
// preferred over an embedded cover.
func FillFolderCovers(dbc *gorm.DB, folders []*FolderRow) error {
	sep := string(filepath.Separator)
	for _, f := range folders {
		if f.Cover != "" || f.EmbeddedCoverTrackID != nil || f.ParentID == 0 {
			continue
		}
		// descendants have a left path starting with this folder's path. a range on left_path can
		// use the abs path index, and avoids LIKE treating % and _ in names as wildcards
		prefix := filepath.Join(f.LeftPath, f.RightPath) + sep
		upper := prefix[:len(prefix)-1] + string(rune(filepath.Separator+1))
		var sub db.Folder
		err := dbc.
			Select("id, cover, embedded_cover_track_id").
			Where("root_dir=? AND left_path>=? AND left_path<?", f.RootDir, prefix, upper).
			Where("cover<>'' OR embedded_cover_track_id IS NOT NULL").
			Order("CASE WHEN cover<>'' THEN 0 ELSE 1 END, left_path, right_path").
			Limit(1).
			Find(&sub).
			Error
		if err != nil && !gorm.IsRecordNotFoundError(err) {
			return fmt.Errorf("find cover under %q: %w", prefix, err)
		}
		f.InheritedCoverID = folderCoverID(&sub)
	}
	return nil
}

func folderCoverID(f *db.Folder) *specid.ID {
	switch {
	case f.ID == 0:
		return nil
	case f.Cover != "":
		return f.SID()
	case f.EmbeddedCoverTrackID != nil:
		return f.EmbeddedCoverTrackSID()
	}
	return nil
}

// folderName is the folder's name, or for a music path's root folder, the music path's.
func folderName(f *db.Folder) string {
	if f.ParentID == 0 {
		return filepath.Base(f.RootDir)
	}
	return f.RightPath
}

// parentFolderName is the name of the folder's parent, the folder's "artist". it's empty for the
// root folder and for folders right under it.
func parentFolderName(f *FolderRow) string {
	if f.Parent == nil || f.Parent.ParentID == 0 {
		return ""
	}
	return f.Parent.RightPath
}

func (f *FolderRow) CoverID() *specid.ID {
	if id := folderCoverID(&f.Folder); id != nil {
		return id
	}
	return f.InheritedCoverID
}

func NewAlbumByFolder(f *FolderRow) *Album {
	a := &Album{
		ID:            f.SID(),
		IsDir:         true,
		ParentID:      f.ParentSID(),
		Album:         folderName(&f.Folder),
		Name:          folderName(&f.Folder),
		Title:         folderName(&f.Folder),
		TrackCount:    f.ChildCount,
		Duration:      f.Duration,
		Created:       f.CreatedAt,
		AverageRating: f.AverageRating,
		PlayCount:     int(math.Ceil(f.PlayCount)),
		Played:        Time{f.PlayTime.Time},
		Artists:       []*ArtistRef{},
		ReleaseTypes:  []string{},
		RecordLabels:  []*RecordLabel{},
		DiscTitles:    []*DiscTitle{},
		Genres:        []*GenreRef{},
		Year:          f.Year,
		Genre:         f.Genre,
		CoverID:       f.CoverID(),
	}
	a.Artist = parentFolderName(f)
	a.DisplayArtist = a.Artist
	if f.Genre != "" {
		a.Genres = append(a.Genres, &GenreRef{Name: f.Genre})
	}
	if f.FolderStar != nil {
		a.Starred = &f.FolderStar.StarDate
	}
	if f.FolderRating != nil {
		a.UserRating = f.FolderRating.Rating
	}
	return a
}

func NewTCAlbumByFolder(f *FolderRow) *TrackChild {
	trCh := &TrackChild{
		ID:            f.SID(),
		IsDir:         true,
		MediaType:     MediaTypeAlbum,
		Title:         folderName(&f.Folder),
		ParentID:      f.ParentSID(),
		CreatedAt:     f.CreatedAt,
		AverageRating: f.AverageRating,
		Year:          f.Year,
		Artists:       []*ArtistRef{},
		AlbumArtists:  []*ArtistRef{},
		Contributors:  []*Contributor{},
		Genres:        []*GenreRef{},
		ISRC:          []string{},
		Duration:      f.Duration,
		Genre:         f.Genre,
		CoverID:       f.CoverID(),
	}
	trCh.Artist = parentFolderName(f)
	trCh.DisplayArtist = trCh.Artist
	trCh.AlbumDisplayArtist = trCh.Artist
	if f.ChildCount > 0 {
		trCh.Album = folderName(&f.Folder)
	}
	if f.Genre != "" {
		trCh.Genres = append(trCh.Genres, &GenreRef{Name: f.Genre})
	}
	if f.FolderStar != nil {
		trCh.Starred = &f.FolderStar.StarDate
	}
	if f.FolderRating != nil {
		trCh.UserRating = f.FolderRating.Rating
	}
	return trCh
}

// NewTCTrackByFolder makes a folder child for a track. parent is the track's folder. the album
// fields come from the track's own tag album, if it has one.
func NewTCTrackByFolder(t *TrackRow, parent *db.Folder) *TrackChild {
	trCh := &TrackChild{
		ID:              t.SID(),
		ContentType:     t.MIME(),
		Suffix:          formatExt(t.Ext()),
		Size:            t.Size,
		Artists:         []*ArtistRef{},
		AlbumArtists:    []*ArtistRef{},
		Contributors:    []*Contributor{},
		Genres:          []*GenreRef{},
		ISRC:            []string{},
		DisplayArtist:   cmp.Or(t.TagTrackArtistCredit, t.TagTrackArtist),
		DisplayComposer: cmp.Or(t.TagComposerCredit, t.TagComposer),
		Title:           cmp.Or(t.TagTitle, t.Filename),
		TrackNumber:     t.TagTrackNumber,
		DiscNumber:      t.TagDiscNumber,
		Path:            filepath.Join(parent.RelPath(), t.Filename),
		ParentID:        parent.SID(),
		Duration:        t.Length,
		BitRate:         t.Bitrate,
		IsDir:           false,
		Type:            TypeMusic,
		MediaType:       MediaTypeSong,
		MusicBrainzID:   t.TagBrainzID,
		CreatedAt:       t.CreatedAt,
		AverageRating:   t.AverageRating,
		Year:            t.TagYear,
		Album:           t.TagAlbum,
		AlbumID:         t.AlbumSID(),
	}

	switch {
	case t.HasEmbeddedCover:
		trCh.CoverID = t.SID()
	case parent.Cover != "":
		trCh.CoverID = parent.SID()
	case parent.EmbeddedCoverTrackID != nil:
		trCh.CoverID = parent.EmbeddedCoverTrackSID()
	case t.Album != nil:
		trCh.CoverID = albumCoverID(t.Album)
	}

	if t.Album != nil {
		trCh.Album = t.Album.TagTitle
	}
	if t.TrackStar != nil {
		trCh.Starred = &t.TrackStar.StarDate
	}
	if t.TrackRating != nil {
		trCh.UserRating = t.TrackRating.Rating
	}
	if t.Play != nil {
		trCh.PlayCount = int(math.Ceil(t.Play.Count))
		trCh.Played = Time{t.Play.Time}
	}
	if len(t.Genres) > 0 {
		trCh.Genre = t.Genres[0].Name
	}
	for _, g := range t.Genres {
		trCh.Genres = append(trCh.Genres, &GenreRef{Name: g.Name})
	}
	for _, trI := range t.ISRCs {
		trCh.ISRC = append(trCh.ISRC, trI.ISRC)
	}
	trackArtists := filterTrackCreditsByRole(t.Credits, db.RoleArtist)
	sort.Slice(trackArtists, func(i, j int) bool {
		return trackArtists[i].ArtistID < trackArtists[j].ArtistID
	})
	if len(trackArtists) > 0 && trackArtists[0].Artist != nil {
		trCh.Artist = cmp.Or(trackArtists[0].CreditedAs, trackArtists[0].Artist.Name)
		trCh.ArtistID = trackArtists[0].Artist.SID()
	}
	for _, c := range trackArtists {
		if c.Artist == nil {
			continue
		}
		trCh.Artists = append(trCh.Artists, &ArtistRef{ID: c.Artist.SID(), Name: cmp.Or(c.CreditedAs, c.Artist.Name)})
	}
	if t.ReplayGainTrackGain != 0 || t.ReplayGainAlbumGain != 0 {
		trCh.ReplayGain = &ReplayGain{
			TrackGain: t.ReplayGainTrackGain,
			TrackPeak: t.ReplayGainTrackPeak,
			AlbumGain: t.ReplayGainAlbumGain,
			AlbumPeak: t.ReplayGainAlbumPeak,
		}
	}
	return trCh
}

// NewTCTrackInDirectory is NewTCTrackByFolder for a track listed inside its folder. its title is the
// file name without the extension, so that the listing reads like the folder does on disk.
func NewTCTrackInDirectory(t *TrackRow, parent *db.Folder) *TrackChild {
	trCh := NewTCTrackByFolder(t, parent)
	trCh.Title = cmp.Or(strings.TrimSuffix(t.Filename, t.Ext()), t.Filename)
	return trCh
}

func NewTCPodcastEpisode(pe *db.PodcastEpisode) *TrackChild {
	trCh := &TrackChild{
		ID:           pe.SID(),
		ContentType:  pe.MIME(),
		Suffix:       pe.Ext(),
		Size:         pe.Size,
		Title:        pe.Title,
		ParentID:     pe.SID(),
		Duration:     pe.Length,
		BitRate:      pe.Bitrate,
		IsDir:        false,
		Type:         TypePodcastEpisode,
		MediaType:    MediaTypeSong,
		CreatedAt:    pe.CreatedAt,
		Album:        pe.Album,
		Artist:       pe.Artist,
		CoverID:      pe.SID(),
		Artists:      []*ArtistRef{},
		AlbumArtists: []*ArtistRef{},
		Contributors: []*Contributor{},
		ISRC:         []string{},
		Genres:       []*GenreRef{},
	}
	if pe.Podcast != nil {
		trCh.ParentID = pe.Podcast.SID()
		trCh.Path = pe.AbsPath()
	}
	return trCh
}

func NewArtistByFolder(f *FolderRow) *Artist {
	a := &Artist{
		ID:            f.SID(),
		Name:          folderName(&f.Folder),
		AlbumCount:    f.ChildCount,
		Roles:         []string{},
		AverageRating: f.AverageRating,
		CoverID:       f.CoverID(),
	}
	if f.FolderStar != nil {
		a.Starred = &f.FolderStar.StarDate
	}
	if f.FolderRating != nil {
		a.UserRating = f.FolderRating.Rating
	}
	return a
}

func NewDirectoryByFolder(f *FolderRow, children []*TrackChild) *Directory {
	d := &Directory{
		ID:            f.SID(),
		Name:          folderName(&f.Folder),
		Children:      children,
		ParentID:      f.ParentSID(),
		AverageRating: f.AverageRating,
	}
	if f.FolderStar != nil {
		d.Starred = &f.FolderStar.StarDate
	}
	if f.FolderRating != nil {
		d.UserRating = f.FolderRating.Rating
	}
	return d
}

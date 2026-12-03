//nolint:goconst
package ctrlsubsonic

import (
	"errors"
	"net/http"

	"github.com/jinzhu/gorm"

	"go.senan.xyz/gonic/db"
	"go.senan.xyz/gonic/server/ctrlsubsonic/params"
	"go.senan.xyz/gonic/server/ctrlsubsonic/spec"
	"go.senan.xyz/gonic/server/ctrlsubsonic/specid"
	"go.senan.xyz/gonic/transcode"
)

// the subsonic spec mentions "artist" a lot when talking about the browse by folder endpoints.
// here the "artists" are the folders directly under a music path, the "albums" are folders, and
// a track's directory is its folder. each track's own album fields still come from its tags.

func (c *Controller) rootFolders(musicFolder string) *gorm.SqlExpr {
	return c.dbc.
		Select("id").
		Model(&db.Folder{}).
		Where("parent_id IS NULL").
		Scopes(spec.WithFolderRootDir(musicFolder)).
		SubQuery()
}

func (c *Controller) ServeGetIndexes(r *http.Request) *spec.Response {
	params := r.Context().Value(CtxParams).(params.Params)
	user := r.Context().Value(CtxUser).(*db.User)
	musicFolder := getMusicFolder(c.musicPaths, params)

	var folders []*spec.FolderRow
	err := c.dbc.
		Scopes(spec.FolderWithChildFolderCounts, spec.FolderWithUserData(user.ID)).
		Where("folders.parent_id IN ?", c.rootFolders(musicFolder)).
		Order("folders.right_path COLLATE NOCASE").
		Find(&folders).
		Error
	if err != nil {
		return spec.NewError(0, "error finding folders: %v", err)
	}
	if err := spec.FillFolderCovers(c.dbc.DB, folders); err != nil {
		return spec.NewError(0, "error finding folder covers: %v", err)
	}
	// [a-z#] -> 27
	indexMap := make(map[string]*spec.Index, 27)
	resp := make([]*spec.Index, 0, 27)
	for _, folder := range folders {
		key := lowerUDecOrHash(folder.IndexRightPath())
		if _, ok := indexMap[key]; !ok {
			indexMap[key] = &spec.Index{
				Name:    key,
				Artists: []*spec.Artist{},
			}
			resp = append(resp, indexMap[key])
		}
		artist := spec.NewArtistByFolder(folder)
		// clients like Symfonium ignore coverArt on indexes, and only load an image from artistImageUrl
		if artist.CoverID != nil {
			artist.ArtistImageURL = c.genArtistCoverURL(r, artist.CoverID, 600)
		}
		indexMap[key].Artists = append(indexMap[key].Artists, artist)
	}

	// tracks directly in a music path
	var tracks []*spec.TrackRow
	err = c.dbc.
		Scopes(spec.LoadTrackByFolder(user.ID)).
		Where("tracks.folder_id IN ?", c.rootFolders(musicFolder)).
		Order("tracks.filename COLLATE NOCASE").
		Find(&tracks).
		Error
	if err != nil {
		return spec.NewError(0, "error finding tracks: %v", err)
	}
	transcodeMeta := streamGetTranscodeMeta(c.dbc, user.ID, params.GetOr("c", ""))
	var children []*spec.TrackChild
	for _, t := range tracks {
		child := spec.NewTCTrackByFolder(t, t.Folder)
		child.TranscodeMeta = transcodeMeta
		children = append(children, child)
	}

	sub := spec.NewResponse()
	sub.Indexes = &spec.Indexes{
		LastModified: 0,
		Index:        resp,
		Children:     children,
	}
	return sub
}

func (c *Controller) ServeGetMusicDirectory(r *http.Request) *spec.Response {
	params := r.Context().Value(CtxParams).(params.Params)
	id, err := params.GetID("id")
	if err != nil {
		return spec.NewError(10, "please provide an `id` parameter")
	}
	user := r.Context().Value(CtxUser).(*db.User)

	switch id.Type {
	case specid.Folder:
	case specid.Album:
		// songs give their tag album as parent in browse by tag mode, which some clients open here
		return c.getMusicDirectoryForAlbum(r, id)
	default:
		return spec.NewError(70, "couldn't find a directory with that id")
	}

	childrenObj := []*spec.TrackChild{}
	folder := &spec.FolderRow{}
	err = c.dbc.
		Scopes(spec.LoadFolder(user.ID)).
		First(folder, id.Value).
		Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return spec.NewError(70, "couldn't find a directory with that id")
	}
	if err != nil {
		return spec.NewError(0, "error finding directory: %v", err)
	}
	// start looking for child childFolders in the current dir
	var childFolders []*spec.FolderRow
	err = c.dbc.
		Scopes(spec.LoadFolder(user.ID)).
		Where("parent_id=?", id.Value).
		Order("folders.right_path COLLATE NOCASE").
		Find(&childFolders).
		Error
	if err != nil {
		return spec.NewError(0, "error finding child folders: %v", err)
	}
	if err := spec.FillFolderCovers(c.dbc.DB, childFolders); err != nil {
		return spec.NewError(0, "error finding folder covers: %v", err)
	}
	for _, ch := range childFolders {
		childrenObj = append(childrenObj, spec.NewTCAlbumByFolder(ch))
	}

	// start looking for child childTracks in the current dir
	var childTracks []*spec.TrackRow
	err = c.dbc.
		Scopes(spec.LoadTrackByFolder(user.ID)).
		Where("folder_id=?", id.Value).
		Order("tracks.tag_disc_number, tracks.tag_track_number").
		Order("filename").
		Find(&childTracks).
		Error
	if err != nil {
		return spec.NewError(0, "error finding child tracks: %v", err)
	}

	transcodeMeta := streamGetTranscodeMeta(c.dbc, user.ID, params.GetOr("c", ""))

	for _, ch := range childTracks {
		toAppend := spec.NewTCTrackByFolder(ch, &folder.Folder)
		if v, _ := params.Get("c"); v == "Jamstash" {
			// jamstash thinks it can't play flacs
			toAppend.ContentType = transcode.CodecMP3.MIME
			toAppend.Suffix = transcode.CodecMP3.Suffix
		}
		toAppend.TranscodeMeta = transcodeMeta
		childrenObj = append(childrenObj, toAppend)
	}
	// respond section
	sub := spec.NewResponse()
	sub.Directory = spec.NewDirectoryByFolder(folder, childrenObj)
	return sub
}

func (c *Controller) getMusicDirectoryForAlbum(r *http.Request, id specid.ID) *spec.Response {
	params := r.Context().Value(CtxParams).(params.Params)
	user := r.Context().Value(CtxUser).(*db.User)

	var album db.Album
	err := c.dbc.First(&album, id.Value).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return spec.NewError(70, "couldn't find a directory with that id")
	}
	if err != nil {
		return spec.NewError(0, "error finding album: %v", err)
	}
	var tracks []*spec.TrackRow
	err = c.dbc.
		Scopes(spec.LoadTrackByFolder(user.ID)).
		Where("album_id=?", id.Value).
		Order("tracks.tag_disc_number, tracks.tag_track_number, tracks.filename").
		Find(&tracks).
		Error
	if err != nil {
		return spec.NewError(0, "error finding album tracks: %v", err)
	}
	transcodeMeta := streamGetTranscodeMeta(c.dbc, user.ID, params.GetOr("c", ""))
	children := []*spec.TrackChild{}
	for _, t := range tracks {
		child := spec.NewTCTrackByFolder(t, t.Folder)
		child.ParentID = album.SID()
		child.TranscodeMeta = transcodeMeta
		children = append(children, child)
	}
	sub := spec.NewResponse()
	sub.Directory = &spec.Directory{
		ID:       album.SID(),
		Name:     album.TagTitle,
		Children: children,
	}
	return sub
}

// ServeGetAlbumList handles the getAlbumList view.
// changes to this function should be reflected in _by_tags.go's
// getAlbumListTwo() function
func (c *Controller) ServeGetAlbumList(r *http.Request) *spec.Response {
	params := r.Context().Value(CtxParams).(params.Params)
	user := r.Context().Value(CtxUser).(*db.User)
	q := c.dbc.DB
	switch v, _ := params.Get("type"); v {
	case "alphabeticalByArtist":
		q = q.Joins(`
			LEFT JOIN folders parent_folders
			ON folders.parent_id=parent_folders.id`)
		q = q.Order("parent_folders.right_path")
	case "alphabeticalByName":
		q = q.Order("folders.right_path")
	case "byYear":
		y1, y2 := params.GetOrInt("fromYear", 1800),
			params.GetOrInt("toYear", 2200)
		// support some clients sending wrong order like DSub
		q = q.Where("EXISTS (SELECT 1 FROM tracks WHERE tracks.folder_id=folders.id AND tracks.tag_year BETWEEN ? AND ?)", min(y1, y2), max(y1, y2))
		q = q.Order("(SELECT max(tracks.tag_year) FROM tracks WHERE tracks.folder_id=folders.id) DESC")
	case "byGenre":
		genre, _ := params.Get("genre")
		q = q.Where(`EXISTS (SELECT 1 FROM tracks
			JOIN track_genres ON track_genres.track_id=tracks.id
			JOIN genres ON genres.id=track_genres.genre_id
			WHERE tracks.folder_id=folders.id AND genres.name=?)`, genre)
		q = q.Order("folders.right_path")
	case "frequent":
		q = q.Scopes(spec.WithFolderPlayStats(user.ID)).Having("play_length > 0").Order("play_length DESC")
	case "newest":
		q = q.Order("folders.created_at DESC")
	case "random":
		q = q.Order(gorm.Expr("random()"))
	case "recent":
		q = q.Scopes(spec.WithFolderPlayStats(user.ID)).Having("play_time IS NOT NULL").Order("play_time DESC")
	case "starred":
		q = q.Joins("JOIN folder_stars ON folders.id=folder_stars.folder_id AND folder_stars.user_id=?", user.ID)
		q = q.Order("folders.right_path")
	case "highest":
		q = q.Joins("JOIN folder_ratings ON folder_ratings.folder_id=folders.id AND folder_ratings.user_id=?", user.ID)
		q = q.Order("folder_ratings.rating DESC")
	default:
		return spec.NewError(10, "unknown value %q for parameter 'type'", v)
	}

	q = q.Scopes(spec.WithFolderRootDir(getMusicFolder(c.musicPaths, params)), spec.FolderHasTracks)

	folders, err := findFolderPage(q, params.GetOrInt("offset", 0), params.GetOrInt("size", 10), spec.LoadFolder(user.ID))
	if err != nil {
		return spec.NewError(0, "error finding albums: %v", err)
	}
	if err := spec.FillFolderCovers(c.dbc.DB, folders); err != nil {
		return spec.NewError(0, "error finding folder covers: %v", err)
	}

	sub := spec.NewResponse()
	sub.Albums = &spec.Albums{
		List: make([]*spec.Album, len(folders)),
	}
	for i, folder := range folders {
		sub.Albums.List[i] = spec.NewAlbumByFolder(folder)
	}
	return sub
}

func (c *Controller) ServeSearchTwo(r *http.Request) *spec.Response {
	params := r.Context().Value(CtxParams).(params.Params)
	user := r.Context().Value(CtxUser).(*db.User)
	query, err := params.Get("query")
	if err != nil {
		return spec.NewError(10, "please provide a `query` parameter")
	}

	var isUUID = validUUID(query)
	var isAll = query == `""`

	fuzzy := buildFuzzy(query)

	musicFolder := getMusicFolder(c.musicPaths, params)
	results := &spec.SearchResultTwo{}

	// search "artists"
	var artists []*spec.FolderRow
	q := c.dbc.
		Scopes(spec.LoadFolder(user.ID)).
		Where(`parent_id IN ?`, c.rootFolders(musicFolder))
	switch {
	case isUUID:
		q = q.Where(0)
	case isAll:
	default:
		q = q.Where(`right_path LIKE ? OR right_path_u_dec LIKE ?`, fuzzy, fuzzy)
	}
	q = q.
		Offset(params.GetOrInt("artistOffset", 0)).
		Limit(params.GetOrInt("artistCount", 20))
	if err := q.Find(&artists).Error; err != nil {
		return spec.NewError(0, "find artists: %v", err)
	}
	for _, a := range artists {
		results.Artists = append(results.Artists, spec.NewDirectoryByFolder(a, nil))
	}

	// search "albums"
	var albums []*spec.FolderRow
	q = c.dbc.
		Scopes(spec.LoadFolder(user.ID), spec.WithFolderRootDir(musicFolder), spec.FolderHasTracks)
	switch {
	case isUUID:
		q = q.Where(`EXISTS (SELECT 1 FROM tracks WHERE tracks.folder_id=folders.id AND tracks.tag_album_brainz_id=?)`, query)
	case isAll:
	default:
		q = q.Where(`right_path LIKE ? OR right_path_u_dec LIKE ?`, fuzzy, fuzzy)
	}
	q = q.
		Offset(params.GetOrInt("albumOffset", 0)).
		Limit(params.GetOrInt("albumCount", 20))
	if err := q.Find(&albums).Error; err != nil {
		return spec.NewError(0, "find albums: %v", err)
	}
	if err := spec.FillFolderCovers(c.dbc.DB, albums); err != nil {
		return spec.NewError(0, "find folder covers: %v", err)
	}
	for _, a := range albums {
		results.Albums = append(results.Albums, spec.NewTCAlbumByFolder(a))
	}

	// search tracks
	var tracks []*spec.TrackRow
	q = c.dbc.
		Scopes(spec.LoadTrackByFolder(user.ID), spec.WithTrackRootDir(musicFolder))
	switch {
	case isUUID:
		q = q.Where(`tag_brainz_id = ?`, query)
	case isAll:
	default:
		q = q.Where(`filename LIKE ?`, fuzzy)
	}
	q = q.
		Offset(params.GetOrInt("songOffset", 0)).
		Limit(params.GetOrInt("songCount", 20))
	if err := q.Find(&tracks).Error; err != nil {
		return spec.NewError(0, "find tracks: %v", err)
	}

	transcodeMeta := streamGetTranscodeMeta(c.dbc, user.ID, params.GetOr("c", ""))

	for _, t := range tracks {
		track := spec.NewTCTrackByFolder(t, t.Folder)
		track.TranscodeMeta = transcodeMeta
		results.Tracks = append(results.Tracks, track)
	}

	sub := spec.NewResponse()
	sub.SearchResultTwo = results
	return sub
}

// ServeGetArtistInfo gives a folder's cover as its image, since the "artists" in browse by folder
// mode are folders. some clients only show folder art from here.
func (c *Controller) ServeGetArtistInfo(r *http.Request) *spec.Response {
	params := r.Context().Value(CtxParams).(params.Params)
	sub := spec.NewResponse()
	sub.ArtistInfo = &spec.ArtistInfo{}

	id, err := params.GetID("id")
	if err != nil || id.Type != specid.Folder {
		return sub
	}
	folder := &spec.FolderRow{}
	if err := c.dbc.First(&folder.Folder, id.Value).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return spec.NewError(70, "folder with id %s not found", id)
		}
		return spec.NewError(0, "find folder: %v", err)
	}
	if err := spec.FillFolderCovers(c.dbc.DB, []*spec.FolderRow{folder}); err != nil {
		return spec.NewError(0, "find folder cover: %v", err)
	}
	if coverID := folder.CoverID(); coverID != nil {
		sub.ArtistInfo.SmallImageURL = c.genArtistCoverURL(r, coverID, 64)
		sub.ArtistInfo.MediumImageURL = c.genArtistCoverURL(r, coverID, 126)
		sub.ArtistInfo.LargeImageURL = c.genArtistCoverURL(r, coverID, 256)
		sub.ArtistInfo.ArtistImageURL = sub.ArtistInfo.LargeImageURL
	}
	return sub
}

func (c *Controller) ServeGetStarred(r *http.Request) *spec.Response {
	params := r.Context().Value(CtxParams).(params.Params)
	user := r.Context().Value(CtxUser).(*db.User)
	musicFolder := getMusicFolder(c.musicPaths, params)

	results := &spec.Starred{}

	// "artists"
	var artists []*spec.FolderRow
	q := c.dbc.
		Scopes(spec.LoadFolder(user.ID)).
		Where(`parent_id IN ?`, c.rootFolders(musicFolder)).
		Joins("JOIN folder_stars ON folders.id=folder_stars.folder_id").
		Where("folder_stars.user_id=?", user.ID)
	if err := q.Find(&artists).Error; err != nil {
		return spec.NewError(0, "find artists: %v", err)
	}
	for _, a := range artists {
		results.Artists = append(results.Artists, spec.NewDirectoryByFolder(a, nil))
	}

	// "albums"
	var albums []*spec.FolderRow
	q = c.dbc.
		Scopes(spec.LoadFolder(user.ID), spec.WithFolderRootDir(musicFolder), spec.FolderHasTracks).
		Joins("JOIN folder_stars ON folders.id=folder_stars.folder_id").
		Where("folder_stars.user_id=?", user.ID)
	if err := q.Find(&albums).Error; err != nil {
		return spec.NewError(0, "find albums: %v", err)
	}
	if err := spec.FillFolderCovers(c.dbc.DB, albums); err != nil {
		return spec.NewError(0, "find folder covers: %v", err)
	}
	for _, a := range albums {
		results.Albums = append(results.Albums, spec.NewTCAlbumByFolder(a))
	}

	// tracks
	var tracks []*spec.TrackRow
	q = c.dbc.
		Scopes(spec.LoadTrackByFolder(user.ID), spec.WithTrackRootDir(musicFolder)).
		Joins("JOIN track_stars ON tracks.id=track_stars.track_id").
		Where("track_stars.user_id=?", user.ID)
	if err := q.Find(&tracks).Error; err != nil {
		return spec.NewError(0, "find tracks: %v", err)
	}

	transcodeMeta := streamGetTranscodeMeta(c.dbc, user.ID, params.GetOr("c", ""))

	for _, t := range tracks {
		track := spec.NewTCTrackByFolder(t, t.Folder)
		track.TranscodeMeta = transcodeMeta
		results.Tracks = append(results.Tracks, track)
	}

	sub := spec.NewResponse()
	sub.Starred = results
	return sub
}

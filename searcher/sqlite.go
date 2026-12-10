package searcher

import (
	"crypto/md5"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	_ "modernc.org/sqlite"
	_ "modernc.org/sqlite/vec"
)

// The sqlite search way keeps image embeddings in ~/.glry/db.sqlite and ranks
// them with sqlite-vec. A query is embedded by the backend's embedding
// service, then matched against the stored vectors.
const (
	// VectorDims is the width of the images.vector column when the backend
	// names none, the width the embedding service returns by default.
	VectorDims = 768
	// sqliteMaxK is the largest k a vec0 KNN query accepts, and so the
	// furthest a page can reach.
	sqliteMaxK = 4096
	// sqliteScopeDirs is how many dirs a scope may hold for its filter to
	// be pushed into the KNN query, where each one costs a pass over the
	// dir_id column. Wider scopes narrow the nearest rows instead.
	sqliteScopeDirs = 16
	// sqliteBusyTimeout is how long a connection waits for another one's
	// lock before it gives up, in milliseconds.
	sqliteBusyTimeout = 5000
)

// sqliteSchema creates the dirs and images tables on a new database, with a
// vector column dimensions wide. The id columns auto-increment, so an
// indexer can insert a dir's path and an image's name, dir_id, digest and
// vector alone.
func sqliteSchema(dimensions int) []string {
	return []string{
		`create table if not exists dirs (
			id integer primary key,
			path text not null unique
		)`,
		fmt.Sprintf(`create virtual table if not exists images using vec0(
			id integer primary key,
			name text,
			dir_id integer,
			digest text,
			vector float[%d]
		)`, dimensions),
	}
}

// SQLite is the sqlite search way: it keeps image embeddings in Path and
// ranks them with sqlite-vec.
type SQLite struct {
	// Path is the database, and Dimensions the width of the vectors it
	// stores, VectorDims when unset. EmbedQuery embeds a query for the
	// vector table, and EmbedImages embeds an image for indexing. OnError
	// reports why an index stopped, for a view to show.
	Path        string
	Dimensions  int
	EmbedQuery  func(string) ([]float32, error)
	EmbedImages func(...string) ([][]float32, error)
	OnError     func(error)
}

// dims returns the width of the vectors s stores, VectorDims when it names
// none.
func (s SQLite) dims() int {
	if s.Dimensions > 0 {
		return s.Dimensions
	}
	return VectorDims
}

// dsn is the DSN of s's database. WAL lets a search read the database while
// an index writes it, and the busy timeout makes a connection wait for
// another one's lock rather than fail a search or stop an index with
// SQLITE_BUSY.
func (s SQLite) dsn() string {
	u := url.URL{Scheme: "file", Path: s.Path}
	q := u.Query()
	q.Set("_busy_timeout", strconv.Itoa(sqliteBusyTimeout))
	q.Set("_journal_mode", "wal")
	u.RawQuery = q.Encode()
	return u.String()
}

// Search embeds query, asks the SQLite vector table for the nearest images,
// and returns the page wanted. A query naming a local image is embedded as
// an image, so the images that look like it come first. It runs on a
// goroutine, so the results it makes are ready for the thumbnails the view
// asks for.
func (s SQLite) Search(query, scope string, page int) ([]Result, int, error) {
	if err := s.EnsureDB(); err != nil {
		return nil, 0, err
	}
	vector, err := queryVector(query, s.EmbedQuery, s.EmbedImages)
	if err != nil {
		return nil, 0, err
	}
	return s.searchVector(vector, scope, page)
}

// searchVector ranks the images nearest vector within scope and returns the
// page wanted, with how many images the scope holds.
func (s SQLite) searchVector(vector []float32, scope string, page int) ([]Result, int, error) {
	dbPath := s.Path
	db, err := sql.Open("sqlite", s.dsn())
	if err != nil {
		return nil, 0, fmt.Errorf("opening %s: %w", dbPath, err)
	}
	defer db.Close()

	// total is how many images the scope holds, which the view's count
	// shows. A KNN query filters vec0 metadata with = or in only, so the
	// scope's expression is matched here, over the dirs of the whole table,
	// in the same pass that counts their images.
	match, err := scopeMatch(scope)
	if err != nil {
		return nil, 0, err
	}
	dirs, err := s.dirs(db)
	if err != nil {
		return nil, 0, fmt.Errorf("reading the dirs of %s: %w", dbPath, err)
	}
	ids, total, err := s.scope(db, match)
	if err != nil {
		return nil, 0, fmt.Errorf("counting %s: %w", dbPath, err)
	}
	if total == 0 {
		return []Result{}, 0, nil
	}

	// The vector table wants a vector as JSON text, and its k limit is the
	// number of nearest rows it takes, 4096 at most. A page holds the rows
	// from its offset up to the end of it, so k must reach the end while
	// still leaving the scope's nearest need rows in hand.
	page = max(page, 1)
	offset := (page - 1) * PageSize
	need := min(offset+PageSize, sqliteMaxK)
	vectorText := s.vectorJSON(vector)

	var results []Result
	switch {
	case match == nil:
		results, err = s.nearest(db, vectorText, dirs, nil, need)
	case len(ids) <= sqliteScopeDirs:
		// The scope is narrow enough to filter inside the KNN query, so
		// its k nearest rows are the nearest rows in scope.
		results, err = s.nearestDirs(db, vectorText, dirs, ids, need)
	default:
		// The scope is too wide to filter inside the KNN query, so the
		// nearest rows are taken first and narrowed afterwards.
		results, err = s.nearestInScope(db, vectorText, dirs, match, need)
	}
	if err != nil {
		return nil, 0, fmt.Errorf("searching %s: %w", dbPath, err)
	}
	if offset < len(results) {
		results = results[offset:]
	} else {
		results = results[:0]
	}
	if len(results) > PageSize {
		results = results[:PageSize]
	}
	return results, total, nil
}

// dirs reads every dir's id and path, so that an image's dir_id can be
// turned back into the path it shows.
func (s SQLite) dirs(db *sql.DB) (map[int64]string, error) {
	rows, err := db.Query(`select id, path from dirs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	dirs := map[int64]string{}
	for rows.Next() {
		var (
			id   int64
			path string
		)
		if err := rows.Scan(&id, &path); err != nil {
			return nil, err
		}
		dirs[id] = path
	}
	return dirs, rows.Err()
}

// scope counts the images in scope and lists the ids of the dirs it
// matches. A scope that matches no dir holds no images.
func (s SQLite) scope(db *sql.DB, match func(string) bool) ([]int64, int, error) {
	if match == nil {
		var total int
		err := db.QueryRow(`select count(*) from images`).Scan(&total)
		return nil, total, err
	}
	rows, err := db.Query(`
		select d.id, d.path, count(i.id)
		from dirs d left join images i on i.dir_id = d.id
		group by d.id`)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var (
		ids   []int64
		total int
	)
	for rows.Next() {
		var (
			id   int64
			path string
			n    int
		)
		if err := rows.Scan(&id, &path, &n); err != nil {
			return nil, 0, err
		}
		if !match(path) || n == 0 {
			continue
		}
		ids = append(ids, id)
		total += n
	}
	return ids, total, rows.Err()
}

// nearestInScope takes the nearest rows that the scope matches. Each pass
// takes k rows of the whole table and the scope narrows them after, so k
// doubles until the scope fills the pages before the wanted one or the table
// runs out.
func (s SQLite) nearestInScope(db *sql.DB, vectorText string, dirs map[int64]string, match func(string) bool, need int) ([]Result, error) {
	var rows int
	if err := db.QueryRow(`select count(*) from images`).Scan(&rows); err != nil {
		return nil, err
	}
	for k := min(need, rows); ; k = min(k*2, rows) {
		results, err := s.nearest(db, vectorText, dirs, match, k)
		if err != nil {
			return nil, err
		}
		if len(results) >= need || k >= rows || k >= sqliteMaxK {
			return results, nil
		}
	}
}

// nearest takes the k rows nearest vector from the images table, keeps those
// whose dir match accepts and returns them with their score, nearest first.
// A nil match keeps every row.
func (s SQLite) nearest(db *sql.DB, vectorText string, dirs map[int64]string, match func(string) bool, k int) ([]Result, error) {
	rows, err := db.Query(`
		select dir_id, name, distance as score
		from images
		where vector match ? and k = ?
		order by distance`, vectorText, k)
	if err != nil {
		return nil, err
	}
	return s.results(rows, k, dirs, match)
}

// nearestDirs takes the k rows nearest vector among those in ids. The dirs
// are filtered by the vec0 scan itself, so k counts rows in scope.
func (s SQLite) nearestDirs(db *sql.DB, vectorText string, dirs map[int64]string, ids []int64, k int) ([]Result, error) {
	args := make([]any, 0, len(ids)+2)
	args = append(args, vectorText, k)
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := db.Query(`
		select dir_id, name, distance as score
		from images
		where vector match ? and k = ? and dir_id in (`+
		strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)
		order by distance`, args...)
	if err != nil {
		return nil, err
	}
	return s.results(rows, k, dirs, nil)
}

// results reads a nearest-images query's dir_id, name and score columns,
// turns each dir_id into its path, and keeps the rows whose dir match
// accepts. A nil match keeps every row.
func (s SQLite) results(rows *sql.Rows, capacity int, dirs map[int64]string, match func(string) bool) ([]Result, error) {
	defer rows.Close()
	results := make([]Result, 0, capacity)
	for rows.Next() {
		var (
			dirID int64
			name  string
			score float64
		)
		if err := rows.Scan(&dirID, &name, &score); err != nil {
			return nil, err
		}
		dir, ok := dirs[dirID]
		if !ok {
			continue
		}
		if match != nil && !match(dir) {
			continue
		}
		path := dir + "/" + name
		result := Result{Path: path, Score: score}
		if info, err := os.Stat(path); err == nil {
			result.Size = info.Size()
		}
		results = append(results, result)
	}
	return results, rows.Err()
}

// EnsureDB creates the database's path and its dirs and images tables when
// they do not exist yet, and leaves an existing database as it is.
func (s SQLite) EnsureDB() error {
	path := s.Path
	if _, err := os.Stat(path); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("reading %s: %w", path, err)
		}
		if dir := filepath.Dir(path); dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return fmt.Errorf("creating %s: %w", dir, err)
			}
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return fmt.Errorf("creating %s: %w", path, err)
		}
		if err := f.Close(); err != nil {
			return fmt.Errorf("creating %s: %w", path, err)
		}
	}

	db, err := sql.Open("sqlite", s.dsn())
	if err != nil {
		return fmt.Errorf("opening %s: %w", path, err)
	}
	defer db.Close()
	for _, statement := range sqliteSchema(s.dims()) {
		if _, err := db.Exec(statement); err != nil {
			return fmt.Errorf("creating the tables in %s: %w", path, err)
		}
	}
	return nil
}

// vectorJSON writes a vector the way sqlite-vec reads one, as
// [0.1,0.2,...].
func (s SQLite) vectorJSON(v []float32) string {
	var b strings.Builder
	b.Grow(len(v)*10 + 2)
	b.WriteByte('[')
	for i, x := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(x), 'g', -1, 32))
	}
	b.WriteByte(']')
	return b.String()
}

// sqliteIndexBatch is how many new images one embedding request carries, and
// so how many images one insert carries.
const sqliteIndexBatch = 8

// sqliteIndexImage is an image being indexed, with the id of its dir, the
// bytes its digest was taken from and that an embedding needs.
type sqliteIndexImage struct {
	path, name string
	dirID      int64
	digest     string
	data       []byte
}

// sqliteIndexRecord is an image a batch inserts, with the place of its vector
// among the batch's embeddings: its own, or the one of the image it copies.
type sqliteIndexRecord struct {
	image  sqliteIndexImage
	vector int
}

// Index adds the images at path to the database, path being an image or a
// folder whose images it finds, under it too when recursive. Images whose
// digest is already in the database are copied or skipped rather than
// embedded again, and the new ones are embedded a batch at a time. The
// channel reports how many of the images it has handled and how many there
// are, and closes when the index is done; the embedding and insertion run on
// a goroutine.
func (s SQLite) Index(path string, recursive bool) (chan Progress, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	if !info.IsDir() && !isEmbeddingImageName(path) {
		return nil, fmt.Errorf("%s is not an image the embedding service reads", path)
	}
	if s.EmbedImages == nil {
		return nil, fmt.Errorf("indexing needs an embedding service")
	}
	if err := s.EnsureDB(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", s.dsn())
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", s.Path, err)
	}
	progress := make(chan Progress)
	go func() {
		defer close(progress)
		defer db.Close()
		paths, err := indexImages(path, info.IsDir(), recursive)
		if err != nil {
			indexFailed(path, err, s.OnError)
			return
		}
		progress <- Progress{Total: len(paths)}
		if err := s.indexFiles(db, paths, progress); err != nil {
			indexFailed(path, err, s.OnError)
		}
	}()
	return progress, nil
}

// Remove deletes path from the database: its image row, and, when path is a
// folder, the rows of its images, those in the folders under it too, and the
// dirs left without an image. A path that is not in the database is left
// alone.
func (s SQLite) Remove(path string) error {
	if err := s.EnsureDB(); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", s.dsn())
	if err != nil {
		return fmt.Errorf("opening %s: %w", s.Path, err)
	}
	defer db.Close()
	// The image path names, then the images of the dir path names and
	// those under it.
	if _, err := db.Exec(`delete from images
		where name = ? and dir_id = (select id from dirs where path = ?)`,
		filepath.Base(path), filepath.Dir(path)); err != nil {
		return fmt.Errorf("removing %s from %s: %w", path, s.Path, err)
	}
	prefix := strings.TrimSuffix(path, string(filepath.Separator)) + string(filepath.Separator)
	if _, err := db.Exec(`delete from images
		where dir_id in (select id from dirs where path = ? or instr(path, ?) = 1)`,
		path, prefix); err != nil {
		return fmt.Errorf("removing %s from %s: %w", path, s.Path, err)
	}
	if _, err := db.Exec(`delete from dirs where id not in (select dir_id from images)`); err != nil {
		return fmt.Errorf("removing %s from %s: %w", path, s.Path, err)
	}
	return nil
}

// Clean deletes the dirs and images the database holds that this machine no
// longer has, reporting what it removed from each dir as it goes. A dir that
// is gone takes its images with it, then the images whose file is gone are
// deleted too.
func (s SQLite) Clean(report func(CleanResult)) error {
	if err := s.EnsureDB(); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", s.dsn())
	if err != nil {
		return fmt.Errorf("opening %s: %w", s.Path, err)
	}
	defer db.Close()

	dirs, err := s.dirs(db)
	if err != nil {
		return fmt.Errorf("reading the dirs of %s: %w", s.Path, err)
	}
	for _, id := range cleanDirIDs(dirs) {
		path := dirs[id]
		gone, err := pathGone(path)
		if err != nil {
			return err
		}
		if !gone {
			continue
		}
		var removed int
		if err := db.QueryRow(`select count(*) from images where dir_id = ?`, id).Scan(&removed); err != nil {
			return fmt.Errorf("counting the images of %s in %s: %w", path, s.Path, err)
		}
		if _, err := db.Exec(`delete from images where dir_id = ?`, id); err != nil {
			return fmt.Errorf("removing the images of %s from %s: %w", path, s.Path, err)
		}
		if _, err := db.Exec(`delete from dirs where id = ?`, id); err != nil {
			return fmt.Errorf("removing %s from %s: %w", path, s.Path, err)
		}
		delete(dirs, id)
		reportClean(report, CleanResult{Path: path, Removed: removed})
	}

	// Read every image's row before deleting any, as the deletions must not
	// run while the table's rows are being read. The dirs left are on this
	// machine, so an image's path is its dir's path and its name.
	type sqliteCleanImage struct {
		id    int64
		name  string
		dirID int64
	}
	rows, err := db.Query(`select id, name, dir_id from images`)
	if err != nil {
		return fmt.Errorf("reading the images of %s: %w", s.Path, err)
	}
	images := map[int64][]sqliteCleanImage{}
	for rows.Next() {
		var image sqliteCleanImage
		if err := rows.Scan(&image.id, &image.name, &image.dirID); err != nil {
			rows.Close()
			return fmt.Errorf("reading the images of %s: %w", s.Path, err)
		}
		images[image.dirID] = append(images[image.dirID], image)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return fmt.Errorf("reading the images of %s: %w", s.Path, err)
	}
	for _, id := range cleanDirIDs(dirs) {
		dir := dirs[id]
		removed := 0
		for _, image := range images[id] {
			path := filepath.Join(dir, image.name)
			gone, err := pathGone(path)
			if err != nil {
				return err
			}
			if !gone {
				continue
			}
			if _, err := db.Exec(`delete from images where id = ?`, image.id); err != nil {
				return fmt.Errorf("removing %s from %s: %w", path, s.Path, err)
			}
			removed++
		}
		if removed > 0 {
			reportClean(report, CleanResult{Path: dir, Removed: removed})
		}
	}
	return nil
}

// pathGone reports whether path is absent from this machine. A path that
// cannot be read for another reason is an error, so that a permission
// problem does not erase its record.
func pathGone(path string) (bool, error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return true, nil
		}
		return false, fmt.Errorf("reading %s: %w", path, err)
	}
	return false, nil
}

// ensureDir returns the id of the dir at path, adding it when the database
// has not seen it before. The upsert's update lets RETURNING give back the
// row's id whether the insert added it or the conflict found it.
func (s SQLite) ensureDir(db *sql.DB, path string) (int64, error) {
	var id int64
	if err := db.QueryRow(`
		insert into dirs(path) values (?)
		on conflict(path) do update set id = id
		returning id`, path).Scan(&id); err != nil {
		return 0, err
	}
	return id, nil
}

// indexFiles adds paths to the database, embedding the images the database
// does not know in batches. It reports each image it handles, with how many
// images there are.
func (s SQLite) indexFiles(db *sql.DB, paths []string, progress chan<- Progress) error {
	// A batch keeps the images to embed and a record of each insert, so
	// that a repeated digest in the same batch is embedded once and its
	// copies take its vector.
	var (
		unique  []sqliteIndexImage
		records []sqliteIndexRecord
		vectors map[string]int
	)
	done, skipped := 0, 0
	// advance reports n images handled, with how many images there are.
	advance := func(n int) {
		done += n
		progress <- Progress{Done: done, Total: len(paths), Skipped: skipped}
	}
	report := func() {
		advance(1)
	}
	// skip reports n images left out of the index.
	skip := func(n int) {
		skipped += n
		advance(n)
	}
	reset := func() {
		unique = unique[:0]
		records = records[:0]
		vectors = nil
	}
	// dirIDs remembers the id of each dir already looked up, so a run of
	// images in one dir asks the database once.
	dirIDs := map[string]int64{}
	dirIDOf := func(path string) (int64, error) {
		if id, ok := dirIDs[path]; ok {
			return id, nil
		}
		id, err := s.ensureDir(db, path)
		if err != nil {
			return 0, err
		}
		dirIDs[path] = id
		return id, nil
	}
	// embedAndInsert embeds the images and inserts them with their vectors.
	// A batch the embedding service rejects is halved and tried again, so
	// that one unreadable image does not stop the index. An image that still
	// fails alone is logged and skipped.
	var embedAndInsert func(images []sqliteIndexImage, records [][]sqliteIndexRecord) error
	embedAndInsert = func(images []sqliteIndexImage, records [][]sqliteIndexRecord) error {
		input := make([]string, len(images))
		for i, image := range images {
			input[i] = base64.StdEncoding.EncodeToString(image.data)
		}
		embedded, err := s.EmbedImages(input...)
		if err != nil {
			if len(images) == 1 {
				log.Printf("skipping %s: %v", images[0].path, err)
				skip(len(records[0]))
				return nil
			}
			mid := len(images) / 2
			if err := embedAndInsert(images[:mid], records[:mid]); err != nil {
				return err
			}
			return embedAndInsert(images[mid:], records[mid:])
		}
		if len(embedded) != len(images) {
			return fmt.Errorf("the embedding service returned %d embeddings for %d images",
				len(embedded), len(images))
		}
		// Insert the batch's images in one statement rather than one per
		// image, and report them once written.
		values := make([]string, 0, len(records))
		args := make([]any, 0, len(records)*4)
		rows := 0
		for i := range images {
			vector := s.vectorJSON(embedded[i])
			for _, record := range records[i] {
				image := record.image
				values = append(values, "(?, ?, ?, ?)")
				args = append(args, image.name, image.dirID, image.digest, vector)
				rows++
			}
		}
		if _, err := db.Exec(`insert into images(name, dir_id, digest, vector) values `+
			strings.Join(values, ", "), args...); err != nil {
			return fmt.Errorf("adding the images: %w", err)
		}
		advance(rows)
		return nil
	}
	flush := func() error {
		if len(records) == 0 {
			reset()
			return nil
		}
		groups := make([][]sqliteIndexRecord, len(unique))
		for _, record := range records {
			groups[record.vector] = append(groups[record.vector], record)
		}
		err := embedAndInsert(unique, groups)
		reset()
		return err
	}

	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			log.Printf("indexing %s: %v", path, err)
			skip(1)
			continue
		}
		name, dir := filepath.Base(path), filepath.Dir(path)
		dirID, err := dirIDOf(dir)
		if err != nil {
			return fmt.Errorf("looking up the dir of %s: %w", path, err)
		}
		digest := fmt.Sprintf("%x", md5.Sum(data))

		// A row with the image's digest and its dir and name is this
		// image already indexed.
		var known bool
		if err := db.QueryRow(`select exists(select 1 from images where digest = ? and dir_id = ? and name = ?)`,
			digest, dirID, name).Scan(&known); err != nil {
			return fmt.Errorf("looking up %s: %w", path, err)
		}
		if known {
			report()
			continue
		}

		image := sqliteIndexImage{path: path, name: name, dirID: dirID, digest: digest, data: data}
		// A row with the digest alone is another copy of the image: insert
		// this path with that row's vector rather than embedding the same
		// picture again.
		copied, err := db.Exec(`insert into images(name, dir_id, digest, vector)
			select ?, ?, ?, vector from images where digest = ? limit 1`,
			name, dirID, digest, digest)
		if err != nil {
			return fmt.Errorf("copying %s: %w", path, err)
		}
		n, err := copied.RowsAffected()
		if err != nil {
			return fmt.Errorf("copying %s: %w", path, err)
		}
		if n > 0 {
			report()
			continue
		}

		// The image is new: embed it with the batch, or, where the batch
		// already holds its digest, take that image's place in its vectors.
		source, seen := vectors[digest]
		if !seen {
			source = len(unique)
			if vectors == nil {
				vectors = map[string]int{}
			}
			vectors[digest] = source
			unique = append(unique, image)
		}
		records = append(records, sqliteIndexRecord{image: image, vector: source})
		if len(records) >= sqliteIndexBatch {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return flush()
}

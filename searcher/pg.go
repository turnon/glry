package searcher

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/pgvector/pgvector-go"
	pgxvec "github.com/pgvector/pgvector-go/pgx"
)

// The postgresql search way keeps image embeddings in a PostgreSQL database
// with the pgvector extension, and ranks them by the inner product of their
// vectors and the query's, which pgvector's <#> operator orders.
//
// The tables mirror the sqlite way's: dirs holds each dir's path, and
// images holds a name, a dir and a digest that identify a file, with the
// vector a search ranks it by, dimensions wide.
func pgSchema(dimensions int) []string {
	return []string{
		`create extension if not exists vector`,
		`create table if not exists glry_dirs (
			id bigserial primary key,
			path text not null unique
		)`,
		fmt.Sprintf(`create table if not exists glry_images (
			id bigserial primary key,
			name text not null,
			dir_id bigint not null references glry_dirs (id),
			digest text not null,
			vector vector(%d) not null
		)`, dimensions),
		`create index if not exists glry_images_digest_idx on glry_images (digest)`,
		`create index if not exists glry_images_dir_idx on glry_images (dir_id)`,
	}
}

// Postgres is the postgresql search way: it keeps image embeddings in the
// database DSN names and ranks them with pgvector.
type Postgres struct {
	// DSN is the database's connection string, and Dimensions the width of
	// the vectors it stores, VectorDims when unset. EmbedQuery embeds a
	// query for the vector table, and EmbedImages embeds an image for
	// indexing. OnError reports why an index stopped, for a view to show.
	DSN         string
	Dimensions  int
	EmbedQuery  func(string) ([]float32, error)
	EmbedImages func(...string) ([][]float32, error)
	OnError     func(error)
}

// dims returns the width of the vectors p stores, VectorDims when it names
// none.
func (p Postgres) dims() int {
	if p.Dimensions > 0 {
		return p.Dimensions
	}
	return VectorDims
}

// connect opens a connection to p's database and registers pgvector's
// types with it, so that a Vector can be sent and a distance read.
func (p Postgres) connect(ctx context.Context) (*pgx.Conn, error) {
	if strings.TrimSpace(p.DSN) == "" {
		return nil, fmt.Errorf(`the postgresql search way needs a "dsn" in search.backends`)
	}
	conn, err := pgx.Connect(ctx, p.DSN)
	if err != nil {
		return nil, fmt.Errorf("opening the postgresql database: %w", err)
	}
	if err := pgxvec.RegisterTypes(ctx, conn); err != nil {
		conn.Close(ctx)
		return nil, fmt.Errorf("registering the vector type: %w", err)
	}
	return conn, nil
}

// EnsureDB creates the vector extension and the dirs and images tables when
// they do not exist yet, and leaves an existing database as it is.
func (p Postgres) EnsureDB(ctx context.Context) error {
	if strings.TrimSpace(p.DSN) == "" {
		return fmt.Errorf(`the postgresql search way needs a "dsn" in search.backends`)
	}
	conn, err := pgx.Connect(ctx, p.DSN)
	if err != nil {
		return fmt.Errorf("opening the postgresql database: %w", err)
	}
	defer conn.Close(ctx)
	for _, statement := range pgSchema(p.dims()) {
		if _, err := conn.Exec(ctx, statement); err != nil {
			return fmt.Errorf("preparing the tables: %w", err)
		}
	}
	return nil
}

// Search embeds query, asks the PostgreSQL vector table for the nearest
// images, and returns the page wanted. A query naming a local image is
// embedded as an image, so the images that look like it come first.
func (p Postgres) Search(query, scope string, page int) ([]Result, int, error) {
	ctx := context.Background()
	if err := p.EnsureDB(ctx); err != nil {
		return nil, 0, err
	}
	vector, err := queryVector(query, p.EmbedQuery, p.EmbedImages)
	if err != nil {
		return nil, 0, err
	}
	conn, err := p.connect(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer conn.Close(ctx)
	return p.searchVector(ctx, conn, vector, scope, page)
}

// searchVector ranks the images nearest vector within scope and returns the
// page wanted, with how many images the scope holds.
func (p Postgres) searchVector(ctx context.Context, conn *pgx.Conn, vector []float32, scope string, page int) ([]Result, int, error) {
	match, err := scopeMatch(scope)
	if err != nil {
		return nil, 0, err
	}
	// total is how many images the scope holds, which the view's count
	// shows. The scope matches dirs, so it is applied to their groups in
	// the same pass that counts their images.
	dirs, err := p.dirs(ctx, conn)
	if err != nil {
		return nil, 0, fmt.Errorf("reading the dirs: %w", err)
	}
	ids, total, err := p.scope(ctx, conn, match)
	if err != nil {
		return nil, 0, fmt.Errorf("counting the images: %w", err)
	}
	if total == 0 {
		return []Result{}, 0, nil
	}

	// The page holds the rows from its offset up to the end of it, nearest
	// first, as the sqlite way orders them.
	page = max(page, 1)
	offset := (page - 1) * PageSize
	var rows pgx.Rows
	vec := pgvector.NewVector(vector)
	if match == nil {
		rows, err = conn.Query(ctx, `
			select dir_id, name, vector <#> $1 as score
			from glry_images
			order by vector <#> $1
			limit $2 offset $3`, vec, PageSize, offset)
	} else {
		rows, err = conn.Query(ctx, `
			select dir_id, name, vector <#> $1 as score
			from glry_images
			where dir_id = any($2)
			order by vector <#> $1
			limit $3 offset $4`, vec, ids, PageSize, offset)
	}
	if err != nil {
		return nil, 0, fmt.Errorf("searching the images: %w", err)
	}
	results, err := p.results(rows, PageSize, dirs)
	if err != nil {
		return nil, 0, fmt.Errorf("searching the images: %w", err)
	}
	return results, total, nil
}

// dirs reads every dir's id and path, so that an image's dir_id can be
// turned back into the path it shows.
func (p Postgres) dirs(ctx context.Context, conn *pgx.Conn) (map[int64]string, error) {
	rows, err := conn.Query(ctx, `select id, path from glry_dirs`)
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
func (p Postgres) scope(ctx context.Context, conn *pgx.Conn, match func(string) bool) ([]int64, int, error) {
	if match == nil {
		var total int
		err := conn.QueryRow(ctx, `select count(*) from glry_images`).Scan(&total)
		return nil, total, err
	}
	rows, err := conn.Query(ctx, `
		select d.id, d.path, count(i.id)
		from glry_dirs d left join glry_images i on i.dir_id = d.id
		group by d.id, d.path`)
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

// results reads a nearest-images query's dir_id, name and score columns,
// turns each dir_id into its dir and the path it shows.
func (p Postgres) results(rows pgx.Rows, capacity int, dirs map[int64]string) ([]Result, error) {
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
		path := dir + "/" + name
		result := Result{Path: path, Score: score}
		if info, err := os.Stat(path); err == nil {
			result.Size = info.Size()
		}
		results = append(results, result)
	}
	return results, rows.Err()
}

// pgIndexBatch is how many new images one embedding request carries, and so
// how many images one insert carries.
const pgIndexBatch = 8

// pgIndexImage is an image being indexed, with the id of its dir, the bytes
// its digest was taken from and that an embedding needs.
type pgIndexImage struct {
	path, name string
	dirID      int64
	digest     string
	data       []byte
}

// pgIndexRecord is an image a batch inserts, with the place of its vector
// among the batch's embeddings: its own, or the one of the image it copies.
type pgIndexRecord struct {
	image  pgIndexImage
	vector int
}

// Index adds the images at path to the database, path being an image or a
// folder whose images it finds, under it too when recursive. Images whose
// digest is already in the database are copied or skipped rather than
// embedded again, and the new ones are embedded a batch at a time. The
// channel reports how many of the images it has handled and how many there
// are, and closes when the index is done; the embedding and insertion run on
// a goroutine.
func (p Postgres) Index(path string, recursive bool) (chan Progress, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	if !info.IsDir() && !isEmbeddingImageName(path) {
		return nil, fmt.Errorf("%s is not an image the embedding service reads", path)
	}
	if p.EmbedImages == nil {
		return nil, fmt.Errorf("indexing needs an embedding service")
	}
	ctx := context.Background()
	if err := p.EnsureDB(ctx); err != nil {
		return nil, err
	}
	conn, err := p.connect(ctx)
	if err != nil {
		return nil, err
	}
	progress := make(chan Progress)
	go func() {
		defer close(progress)
		defer conn.Close(ctx)
		paths, err := indexImages(path, info.IsDir(), recursive)
		if err != nil {
			indexFailed(path, err, p.OnError)
			return
		}
		progress <- Progress{Total: len(paths)}
		if err := p.indexFiles(ctx, conn, paths, progress); err != nil {
			indexFailed(path, err, p.OnError)
		}
	}()
	return progress, nil
}

// Remove deletes path from the database: its image row, and, when path is a
// folder, the rows of its images, those in the folders under it too, and the
// dirs left without an image. A path that is not in the database is left
// alone.
func (p Postgres) Remove(path string) error {
	ctx := context.Background()
	if err := p.EnsureDB(ctx); err != nil {
		return err
	}
	conn, err := p.connect(ctx)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	// The image path names, then the images of the dir path names and
	// those under it.
	if _, err := conn.Exec(ctx, `delete from glry_images
		where name = $1 and dir_id = (select id from glry_dirs where path = $2)`,
		filepath.Base(path), filepath.Dir(path)); err != nil {
		return fmt.Errorf("removing %s from the postgresql database: %w", path, err)
	}
	prefix := strings.TrimSuffix(path, string(filepath.Separator)) + string(filepath.Separator)
	if _, err := conn.Exec(ctx, `delete from glry_images
		where dir_id in (select id from glry_dirs where path = $1 or left(path, length($2)) = $2)`,
		path, prefix); err != nil {
		return fmt.Errorf("removing %s from the postgresql database: %w", path, err)
	}
	if _, err := conn.Exec(ctx, `delete from glry_dirs where id not in (select dir_id from glry_images)`); err != nil {
		return fmt.Errorf("removing %s from the postgresql database: %w", path, err)
	}
	return nil
}

// Clean deletes the dirs and images the database holds that this machine no
// longer has, reporting what it removed from each dir as it goes. A dir that
// is gone takes its images with it, then the images whose file is gone are
// deleted too.
func (p Postgres) Clean(report func(CleanResult)) error {
	ctx := context.Background()
	if err := p.EnsureDB(ctx); err != nil {
		return err
	}
	conn, err := p.connect(ctx)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)

	dirs, err := p.dirs(ctx, conn)
	if err != nil {
		return fmt.Errorf("reading the dirs: %w", err)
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
		if err := conn.QueryRow(ctx, `select count(*) from glry_images where dir_id = $1`, id).Scan(&removed); err != nil {
			return fmt.Errorf("counting the images of %s in the postgresql database: %w", path, err)
		}
		if _, err := conn.Exec(ctx, `delete from glry_images where dir_id = $1`, id); err != nil {
			return fmt.Errorf("removing the images of %s from the postgresql database: %w", path, err)
		}
		if _, err := conn.Exec(ctx, `delete from glry_dirs where id = $1`, id); err != nil {
			return fmt.Errorf("removing %s from the postgresql database: %w", path, err)
		}
		delete(dirs, id)
		reportClean(report, CleanResult{Path: path, Removed: removed})
	}

	// Read every image's row before deleting any, as the deletions must not
	// run while the table's rows are being read. The dirs left are on this
	// machine, so an image's path is its dir's path and its name.
	type pgCleanImage struct {
		id    int64
		name  string
		dirID int64
	}
	rows, err := conn.Query(ctx, `select id, name, dir_id from glry_images`)
	if err != nil {
		return fmt.Errorf("reading the images: %w", err)
	}
	images := map[int64][]pgCleanImage{}
	for rows.Next() {
		var image pgCleanImage
		if err := rows.Scan(&image.id, &image.name, &image.dirID); err != nil {
			rows.Close()
			return fmt.Errorf("reading the images: %w", err)
		}
		images[image.dirID] = append(images[image.dirID], image)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return fmt.Errorf("reading the images: %w", err)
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
			if _, err := conn.Exec(ctx, `delete from glry_images where id = $1`, image.id); err != nil {
				return fmt.Errorf("removing %s from the postgresql database: %w", path, err)
			}
			removed++
		}
		if removed > 0 {
			reportClean(report, CleanResult{Path: dir, Removed: removed})
		}
	}
	return nil
}

// ensureDir returns the id of the dir at path, adding it when the database
// has not seen it before. The upsert's update lets RETURNING give back the
// row's id whether the insert added it or the conflict found it.
func (p Postgres) ensureDir(ctx context.Context, conn *pgx.Conn, path string) (int64, error) {
	var id int64
	if err := conn.QueryRow(ctx, `
		insert into glry_dirs(path) values ($1)
		on conflict(path) do update set path = excluded.path
		returning id`, path).Scan(&id); err != nil {
		return 0, err
	}
	return id, nil
}

// indexFiles adds paths to the database, embedding the images the database
// does not know in batches. It reports each image it handles, with how many
// images there are.
func (p Postgres) indexFiles(ctx context.Context, conn *pgx.Conn, paths []string, progress chan<- Progress) error {
	// A batch keeps the images to embed and a record of each insert, so
	// that a repeated digest in the same batch is embedded once and its
	// copies take its vector.
	var (
		unique  []pgIndexImage
		records []pgIndexRecord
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
		id, err := p.ensureDir(ctx, conn, path)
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
	var embedAndInsert func(images []pgIndexImage, records [][]pgIndexRecord) error
	embedAndInsert = func(images []pgIndexImage, records [][]pgIndexRecord) error {
		input := make([]string, len(images))
		for i, image := range images {
			input[i] = base64.StdEncoding.EncodeToString(image.data)
		}
		embedded, err := p.EmbedImages(input...)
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
			vector := pgvector.NewVector(embedded[i])
			for _, record := range records[i] {
				image := record.image
				values = append(values, fmt.Sprintf("($%d, $%d, $%d, $%d)",
					rows*4+1, rows*4+2, rows*4+3, rows*4+4))
				args = append(args, image.name, image.dirID, image.digest, vector)
				rows++
			}
		}
		if _, err := conn.Exec(ctx, `insert into glry_images(name, dir_id, digest, vector) values `+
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
		groups := make([][]pgIndexRecord, len(unique))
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
		if err := conn.QueryRow(ctx, `select exists(select 1 from glry_images where digest = $1 and dir_id = $2 and name = $3)`,
			digest, dirID, name).Scan(&known); err != nil {
			return fmt.Errorf("looking up %s: %w", path, err)
		}
		if known {
			report()
			continue
		}

		image := pgIndexImage{path: path, name: name, dirID: dirID, digest: digest, data: data}
		// A row with the digest alone is another copy of the image: insert
		// this path with that row's vector rather than embedding the same
		// picture again.
		copied, err := conn.Exec(ctx, `insert into glry_images(name, dir_id, digest, vector)
			select $1, $2, $3, vector from glry_images where digest = $4 limit 1`,
			name, dirID, digest, digest)
		if err != nil {
			return fmt.Errorf("copying %s: %w", path, err)
		}
		if copied.RowsAffected() > 0 {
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
		records = append(records, pgIndexRecord{image: image, vector: source})
		if len(records) >= pgIndexBatch {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return flush()
}

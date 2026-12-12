package postgres

import (
	"context"
	"fmt"
)

// EmbeddingWidth returns the width the memories.embedding column was created
// with. It can differ from the dims Open was given: the schema is created with
// CREATE TABLE IF NOT EXISTS, so an existing table keeps its original width.
func (s *Store) EmbeddingWidth(ctx context.Context) (int, error) {
	var width int
	err := s.pool.QueryRow(ctx, `
		SELECT atttypmod FROM pg_attribute
		 WHERE attrelid = 'memories'::regclass AND attname = 'embedding'`).Scan(&width)
	if err != nil {
		return 0, fmt.Errorf("postgres: embedding width: %w", err)
	}
	return width, nil
}

package pgmig

import (
	"context"
	"log/slog"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestConnect(t *testing.T) {

	dsn := "postgres://jack:secret@localhost:2/mydb"
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	mig := New(log, Config{}, nil)
	ctx := context.Background()
	_, err := mig.Connect(ctx, dsn)
	assert.NotNil(t, err)
}

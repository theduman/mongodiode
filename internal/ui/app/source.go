package app

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/theduman/mongodiode/internal/config"
	"github.com/theduman/mongodiode/internal/readonly"
)

// Source is everything the UI needs from a connection; tests use a fake.
type Source interface {
	Conn() config.Connection
	ServerInfo() readonly.Info
	Databases(ctx context.Context) ([]readonly.DBInfo, error)
	Collections(ctx context.Context, db string) ([]readonly.CollInfo, error)
	Indexes(ctx context.Context, db, coll string) ([]readonly.IndexInfo, error)
	Find(ctx context.Context, db, coll string, q readonly.FindQuery) ([]bson.Raw, error)
	Count(ctx context.Context, db, coll string, filter bson.D) (int64, error)
	Estimated(ctx context.Context, db, coll string) (int64, error)
	Sample(ctx context.Context, db, coll string, n int) ([]bson.Raw, error)
	Close() error
}

type Connector func(ctx context.Context, c config.Connection) (Source, error)

// MongoConnector opens a real read-only client. The password comes from the
// OS keyring unless the connection carries one (an unsaved form).
func MongoConnector(ctx context.Context, c config.Connection) (Source, error) {
	pw := c.Password
	if pw == "" && !c.NoSavedPassword {
		var err error
		if pw, err = config.Password(c.Name); err != nil {
			return nil, err
		}
	}
	cl, err := readonly.Open(ctx, c, pw)
	if err != nil {
		return nil, err
	}
	return mongoSource{cl}, nil
}

type mongoSource struct{ cl *readonly.Client }

func (s mongoSource) Conn() config.Connection   { return s.cl.Conn }
func (s mongoSource) ServerInfo() readonly.Info { return s.cl.Info }
func (s mongoSource) Close() error              { return s.cl.Close() }
func (s mongoSource) Databases(ctx context.Context) ([]readonly.DBInfo, error) {
	return s.cl.ListDatabases(ctx)
}
func (s mongoSource) Collections(ctx context.Context, db string) ([]readonly.CollInfo, error) {
	return s.cl.ListCollections(ctx, db)
}
func (s mongoSource) Indexes(ctx context.Context, db, coll string) ([]readonly.IndexInfo, error) {
	return s.cl.ListIndexes(ctx, db, coll)
}
func (s mongoSource) Find(ctx context.Context, db, coll string, q readonly.FindQuery) ([]bson.Raw, error) {
	return s.cl.Find(ctx, db, coll, q)
}
func (s mongoSource) Count(ctx context.Context, db, coll string, f bson.D) (int64, error) {
	return s.cl.Count(ctx, db, coll, f)
}
func (s mongoSource) Estimated(ctx context.Context, db, coll string) (int64, error) {
	return s.cl.EstimatedCount(ctx, db, coll)
}
func (s mongoSource) Sample(ctx context.Context, db, coll string, n int) ([]bson.Raw, error) {
	return s.cl.Sample(ctx, db, coll, n)
}

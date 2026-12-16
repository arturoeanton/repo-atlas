package detect

import "strings"

// driverKinds maps database driver imports (module prefixes) to the engine.
// A repo can talk to several databases (e.g. an IDE with its own SQLite
// catalog that also inspects MySQL), so the engine is decided per file, then
// per directory, and only then per repo.
var driverKinds = []struct{ prefix, kind string }{
	{"modernc.org/sqlite", "sqlite"}, {"github.com/mattn/go-sqlite3", "sqlite"}, {"github.com/glebarez/sqlite", "sqlite"},
	{"gorm.io/driver/sqlite", "sqlite"}, {"sqlite3", "sqlite"}, {"better-sqlite3", "sqlite"}, {"Microsoft.Data.Sqlite", "sqlite"},
	{"github.com/lib/pq", "postgres"}, {"github.com/jackc/pgx", "postgres"}, {"gorm.io/driver/postgres", "postgres"},
	{"psycopg", "postgres"}, {"asyncpg", "postgres"}, {"pg", "postgres"}, {"Npgsql", "postgres"},
	{"github.com/go-sql-driver/mysql", "mysql"}, {"gorm.io/driver/mysql", "mysql"}, {"pymysql", "mysql"},
	{"mysql.connector", "mysql"}, {"mysql2", "mysql"}, {"mysql", "mysql"}, {"MySql.Data", "mysql"}, {"MySqlConnector", "mysql"},
	{"github.com/microsoft/go-mssqldb", "sqlserver"}, {"github.com/denisenkom/go-mssqldb", "sqlserver"},
	{"gorm.io/driver/sqlserver", "sqlserver"}, {"mssql", "sqlserver"}, {"tedious", "sqlserver"},
	{"Microsoft.Data.SqlClient", "sqlserver"}, {"System.Data.SqlClient", "sqlserver"},
	{"go.mongodb.org/mongo-driver", "mongodb"}, {"github.com/couchbase/gocb", "couchbase"}, {"couchbase", "couchbase"},
	{"github.com/redis/go-redis", "redis"}, {"github.com/go-redis/redis", "redis"}, {"github.com/gomodule/redigo", "redis"}, {"redis", "redis"}, {"ioredis", "redis"}, {"StackExchange.Redis", "redis"},
	{"github.com/gocql/gocql", "cassandra"}, {"cassandra-driver", "cassandra"}, {"go.etcd.io/bbolt", "bolt"}, {"github.com/dgraph-io/badger", "badger"},
	{"github.com/elastic/go-elasticsearch", "elasticsearch"}, {"@elastic/elasticsearch", "elasticsearch"}, {"elasticsearch", "elasticsearch"},
	{"github.com/aws/aws-sdk-go-v2/service/dynamodb", "dynamodb"}, {"@aws-sdk/client-dynamodb", "dynamodb"}, {"pymongo", "mongodb"}, {"mongodb", "mongodb"}, {"mongoose", "mongodb"}, {"MongoDB.Driver", "mongodb"},
}

// DriverKind returns the database engine of a driver import, or "".
func DriverKind(module string) string {
	for _, d := range driverKinds {
		if module == d.prefix || strings.HasPrefix(module, d.prefix+"/") || strings.HasPrefix(module, d.prefix+".") {
			return d.kind
		}
	}
	return ""
}

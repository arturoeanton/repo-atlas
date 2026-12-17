package config

import (
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// tfKinds: the managed services a Terraform resource type stands for. Types
// whose engine is an attribute (RDS, Cloud SQL) are in tfEngineTypes.
var tfKinds = map[string]string{
	"google_redis_instance": "redis", "aws_elasticache_cluster": "redis", "aws_elasticache_replication_group": "redis",
	"aws_elasticache_serverless_cache": "redis", "azurerm_redis_cache": "redis", "aws_memorydb_cluster": "redis",
	"azurerm_postgresql_server": "postgres", "azurerm_postgresql_flexible_server": "postgres", "google_alloydb_cluster": "postgres",
	"azurerm_mysql_server": "mysql", "azurerm_mysql_flexible_server": "mysql",
	"azurerm_mssql_server": "sqlserver", "azurerm_mssql_database": "sqlserver", "azurerm_sql_server": "sqlserver",
	"aws_docdb_cluster": "mongodb", "mongodbatlas_cluster": "mongodb", "mongodbatlas_advanced_cluster": "mongodb",
	"azurerm_cosmosdb_account": "cosmosdb", "aws_dynamodb_table": "dynamodb", "google_spanner_instance": "spanner",
	"google_firestore_database": "firestore", "google_bigtable_instance": "bigtable",
	"aws_msk_cluster": "kafka", "aws_msk_serverless_cluster": "kafka", "confluent_kafka_cluster": "kafka", "azurerm_eventhub_namespace": "kafka",
	"aws_sqs_queue": "sqs", "aws_sns_topic": "sns", "google_pubsub_topic": "pubsub", "aws_mq_broker": "rabbitmq",
	"azurerm_servicebus_namespace": "servicebus", "aws_kinesis_stream": "kinesis",
	"aws_s3_bucket": "s3", "google_storage_bucket": "gcs", "azurerm_storage_account": "blob",
	"aws_opensearch_domain": "elasticsearch", "aws_elasticsearch_domain": "elasticsearch", "elasticstack_elasticsearch_index": "elasticsearch",
}

// tfEngineTypes name their engine in an attribute.
var tfEngineTypes = map[string]string{
	"aws_db_instance": "engine", "aws_rds_cluster": "engine", "google_sql_database_instance": "database_version",
}

var (
	tfResourceRe = regexp.MustCompile(`(?m)^\s*resource\s+"([a-z0-9_]+)"\s+"([^"]+)"\s*\{`)
	tfAttrRe     = regexp.MustCompile(`(?m)^\s*([a-z_]+)\s*=\s*"([^"$]*)"`)
)

func tfEngineKind(v string) string {
	v = strings.ToLower(v)
	switch {
	case strings.Contains(v, "postgres"):
		return "postgres"
	case strings.Contains(v, "mysql"), strings.Contains(v, "mariadb"):
		return "mysql"
	case strings.Contains(v, "sqlserver"):
		return "sqlserver"
	case strings.Contains(v, "oracle"):
		return "oracle"
	}
	return ""
}

// tfBlock returns the body of the block that opens at the brace at open,
// skipping braces inside strings and comments' worth of text only as far
// as quotes go (HCL strings are double-quoted).
func tfBlock(s string, open int) string {
	depth, inStr := 0, false
	for i := open; i < len(s); i++ {
		switch c := s[i]; {
		case inStr && c == '\\':
			i++
		case inStr:
			inStr = c != '"'
		case c == '"':
			inStr = true
		case c == '{':
			depth++
		case c == '}':
			depth--
			if depth == 0 {
				return s[open+1 : i]
			}
		}
	}
	return s[open+1:]
}

// terraformInfra reads the managed infrastructure a repo's Terraform
// declares: databases, caches, brokers, queues and buckets. The name is the
// resource's «name» (or its label); the files are read, never applied.
func terraformInfra(repo string, inv model.Inventory, src map[string][]byte) []model.InfraRef {
	files := append([]string(nil), inv.Terraform...)
	sort.Strings(files)
	var out []model.InfraRef
	for _, p := range files {
		s := string(src[p])
		for _, m := range tfResourceRe.FindAllStringSubmatchIndex(s, -1) {
			typ, label := s[m[2]:m[3]], s[m[4]:m[5]]
			body := tfBlock(s, m[1]-1)
			attrs := map[string]string{}
			depth := 0
			for _, ln := range strings.Split(body, "\n") { // top-level attributes only
				if depth == 0 {
					if a := tfAttrRe.FindStringSubmatch(ln); a != nil {
						if _, ok := attrs[a[1]]; !ok {
							attrs[a[1]] = a[2]
						}
					}
				}
				depth += strings.Count(ln, "{") - strings.Count(ln, "}")
			}
			kind := tfKinds[typ]
			if attr, ok := tfEngineTypes[typ]; ok {
				kind = tfEngineKind(attrs[attr])
			}
			if kind == "" {
				continue
			}
			name := attrs["name"]
			for _, k := range []string{"identifier", "cluster_identifier", "bucket", "cluster_name", "replication_group_id", "cluster_id"} {
				if name == "" {
					name = attrs[k]
				}
			}
			if name == "" {
				name = label
			}
			line := strings.Count(s[:m[2]], "\n") + 1
			out = append(out, model.InfraRef{Kind: kind, Name: name, Evidence: model.Evidence{Repo: repo, Path: p, Line: line,
				Snippet: `resource "` + typ + `" "` + label + `"`}})
		}
	}
	return out
}

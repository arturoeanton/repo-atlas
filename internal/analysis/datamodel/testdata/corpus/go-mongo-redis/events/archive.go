package events

import (
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/elastic/go-elasticsearch/v8"
)

func Archive(ctx context.Context, ddb *dynamodb.Client, es *elasticsearch.Client, body string) error {
	_, err := ddb.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String("events-archive"),
	})
	if err != nil {
		return err
	}
	_, err = es.Index("audit-events", strings.NewReader(body))
	return err
}

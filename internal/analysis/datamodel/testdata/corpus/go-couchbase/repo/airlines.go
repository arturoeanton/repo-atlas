package repo

import (
	"github.com/couchbase/gocb/v2"
)

type Airline struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Country string `json:"country"`
}

type Repo struct {
	cluster *gocb.Cluster
	bucket  string
}

func (r *Repo) airlines() *gocb.Collection {
	return r.cluster.Bucket("travel-sample").Scope("inventory").Collection("airline")
}

func (r *Repo) Get(id string) (*Airline, error) {
	res, err := r.airlines().Get(id, nil)
	if err != nil {
		return nil, err
	}
	var a Airline
	return &a, res.Content(&a)
}

func (r *Repo) Save(id string, a Airline) error {
	_, err := r.airlines().Upsert(id, a, nil)
	return err
}

func (r *Repo) ByCountry(country string) (*gocb.QueryResult, error) {
	return r.cluster.Query("SELECT a.* FROM `travel-sample`.`inventory`.`airline` a WHERE a.country = $country",
		&gocb.QueryOptions{NamedParameters: map[string]interface{}{"country": country}})
}

func (r *Repo) Hotels() (*gocb.QueryResult, error) {
	return r.cluster.Query("SELECT h.name FROM `"+r.bucket+"` h WHERE h.type = 'hotel'", nil)
}

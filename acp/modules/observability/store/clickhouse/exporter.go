// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs LLC licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package clickhouse

import (
	"gopkg.in/yaml.v3"
)

// WriterUser is users.xml's login that inserts spans: the collector's.
const WriterUser = "acp_writer"

// exporterConfig is the OTel collector's clickhouse exporter settings.
type exporterConfig struct {
	Endpoint        string `yaml:"endpoint"`
	Database        string `yaml:"database"`
	Username        string `yaml:"username"`
	Password        string `yaml:"password"`
	CreateSchema    bool   `yaml:"create_schema"`
	TracesTableName string `yaml:"traces_table_name"`
}

// ExporterConfig is the OTel collector's clickhouse exporter settings: it
// inserts into the span table at url as WriterUser, reading the password
// from passwordFile. observability-controller migrate creates the table, so the
// exporter never does.
func ExporterConfig(url, database, passwordFile string) (string, error) {
	database = databaseOr(database)
	// The URL and database the store would refuse, the exporter is not given.
	if _, err := newClient(url, database, "", ""); err != nil {
		return "", err
	}
	b, err := yaml.Marshal(exporterConfig{
		Endpoint:        url,
		Database:        database,
		Username:        WriterUser,
		Password:        "${file:" + passwordFile + "}",
		CreateSchema:    false,
		TracesTableName: Table,
	})
	return string(b), err
}

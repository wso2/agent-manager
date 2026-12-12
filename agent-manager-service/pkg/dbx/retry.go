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

package dbx

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db/connpool"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
)

// retryAttempts is how many times RetryTx runs a transaction, and retryBackoff the wait before the second run,
// doubled before each later one and jittered by up to half.
const (
	retryAttempts = 3
	retryBackoff  = 50 * time.Millisecond
)

// Retryable reports an error after which running the whole transaction again may succeed: another transaction held
// a lock it needed (dberr.IsLockConflict), or held SQLite's writer turn too long (connpool.ErrWriterBusy).
func Retryable(err error) bool {
	return dberr.IsLockConflict(err) || errors.Is(err, connpool.ErrWriterBusy)
}

// RetryTx runs fn in a transaction on db and runs the whole transaction again, up to three times in all, when it
// fails with a Retryable error. A statement is never retried inside the same transaction: on PostgreSQL the first
// failure aborts it. fn must therefore be safe to run more than once.
func RetryTx(ctx context.Context, db *gorm.DB, fn func(tx *gorm.DB) error) error {
	wait := retryBackoff
	for attempt := 1; ; attempt++ {
		err := db.WithContext(ctx).Transaction(fn)
		if err == nil || attempt == retryAttempts || !Retryable(err) {
			return err
		}
		jitter := time.Duration(rand.Int64N(int64(wait / 2)))
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait + jitter):
		}
		wait *= 2
	}
}

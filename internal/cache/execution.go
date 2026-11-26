package cache

import (
	"context"
	"errors"
	"time"

	data "github.com/antonio-alexander/go-blog-cache/internal/data"
	"github.com/redis/go-redis/v9"

	pkgerrors "github.com/antonio-alexander/go-blog-cache/internal/pkg/errors"
)

func validateEmployeeSearch(s data.EmployeeSearch) error {
	if len(s.EmpNos) > 0 &&
		len(s.FirstNames) <= 0 &&
		len(s.LastNames) <= 0 &&
		len(s.Gender) <= 0 {
		return nil
	}
	return pkgerrors.ErrNotCacheable
}

func hasExpired(expiresAt int64) bool {
	return time.Since(time.Unix(0, expiresAt)) > 0
}

func pipeExec(ctx context.Context, pipe redis.Pipeliner) error {
	errs := make([]error, 0)
	cmdErrs, err := pipe.Exec(ctx)
	if err != nil {
		errs = append(errs, err)
	}
	for _, cmdErr := range cmdErrs {
		if err := cmdErr.Err(); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

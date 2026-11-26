package logic

import (
	sql "github.com/antonio-alexander/go-blog-cache/internal/sql"

	pkgerrors "github.com/antonio-alexander/go-blog-cache/internal/pkg/errors"
)

var ErrLogicNotOpened = pkgerrors.Must(pkgerrors.New("logic not oepened"))

type Logic interface {
	sql.Sql
}

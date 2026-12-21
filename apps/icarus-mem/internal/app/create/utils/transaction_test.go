package utils

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/create/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

func TestWriteCreateWithoutDatabase(t *testing.T) {
	called := false
	err := WriteCreate(context.Background(), nil, nil, "entity", []memory.Memory{{}}, false, func(*gorm.DB, int, uuid.UUID) error {
		called = true
		return nil
	})
	var failure *dto.CreateError
	if called || !errors.Is(err, gorm.ErrInvalidDB) || !errors.As(err, &failure) || failure.Stage != "begin" || failure.Outcome != "not_applied" || len(failure.Issues) != 1 || failure.Issues[0].ObjectType != "entity" {
		t.Fatalf("缺少数据库时应在副表回调之前返回未写入错误: called=%v, error=%#v", called, err)
	}
}

type fakePool struct {
	gorm.ConnPool
	tx *fakeTx
}

func (p *fakePool) BeginTx(context.Context, *sql.TxOptions) (gorm.ConnPool, error) {
	p.tx.begins++
	return p.tx, nil
}

type fakeTx struct {
	gorm.ConnPool
	begins, commits, rollbacks int
	commitErr, rollbackErr     error
}

func (tx *fakeTx) Commit() error   { tx.commits++; return tx.commitErr }
func (tx *fakeTx) Rollback() error { tx.rollbacks++; return tx.rollbackErr }

func openFakeDB(t *testing.T) (*gorm.DB, *fakeTx) {
	t.Helper()
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 dbname=unused"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	tx := &fakeTx{ConnPool: db.Statement.ConnPool}
	db.Statement.ConnPool = &fakePool{ConnPool: db.Statement.ConnPool, tx: tx}
	return db, tx
}

func TestWriteStandalone(t *testing.T) {
	err := WriteStandalone(context.Background(), nil, "channel", false, func(*gorm.DB) error { return nil })
	var failure *dto.CreateError
	if !errors.Is(err, gorm.ErrInvalidDB) || !errors.As(err, &failure) || failure.Stage != "begin" || failure.Outcome != "not_applied" {
		t.Fatalf("nil db 期望 UnavailableCreate: %#v", err)
	}

	db, tx := openFakeDB(t)
	if err := WriteStandalone(context.Background(), db, "channel", false, func(got *gorm.DB) error {
		if got.Statement.ConnPool != tx {
			t.Fatal("必须传入同一事务")
		}
		return nil
	}); err != nil || tx.begins != 1 || tx.commits != 1 || tx.rollbacks != 0 {
		t.Fatalf("正常提交状态异常: err=%v tx=%+v", err, tx)
	}

	// 回调返回带业务码的 *apperr.Error + *dto.CreateError 时，应回滚且保留业务码与详情
	db, tx = openFakeDB(t)
	bizErr := apperr.WithDetails(
		apperr.New(apperr.CodeResourceConflict, "主题名称已存在", gorm.ErrDuplicatedKey),
		&dto.CreateError{
			Stage: "validate", Outcome: "not_applied", Cause: gorm.ErrDuplicatedKey,
			Issues: []dto.CreateIssue{{ObjectType: "channel", Path: "name", Reason: "已存在同名活跃主题"}},
		},
	)
	err = WriteStandalone(context.Background(), db, "channel", false, func(*gorm.DB) error { return bizErr })
	code, msg, details, _ := apperr.Resolve(err, apperr.CodeResourceNotFound)
	resolvedFailure, ok := details.(*dto.CreateError)
	if code != apperr.CodeResourceConflict || msg != "主题名称已存在" || !ok || resolvedFailure.Outcome != "not_applied" || tx.rollbacks != 1 || tx.commits != 0 {
		t.Fatalf("业务错误保留失败: code=%d msg=%q details=%#v tx=%+v err=%v", code, msg, details, tx, err)
	}

	// 回滚本身失败时升级为 unknown
	db, tx = openFakeDB(t)
	tx.rollbackErr = errors.New("rollback failed")
	err = WriteStandalone(context.Background(), db, "channel", false, func(*gorm.DB) error { return bizErr })
	_, _, details, _ = apperr.Resolve(err, apperr.CodeResourceNotFound)
	resolvedFailure, _ = details.(*dto.CreateError)
	if resolvedFailure == nil || resolvedFailure.Outcome != "unknown" {
		t.Fatalf("回滚失败必须升级为 unknown: %#v (%v)", details, err)
	}

	// 普通 DB 错误应包装为 write_<objectType> + rolled_back
	db, tx = openFakeDB(t)
	rawErr := errors.New("db write error")
	err = WriteStandalone(context.Background(), db, "link", true, func(*gorm.DB) error { return rawErr })
	if !errors.Is(err, rawErr) || !errors.As(err, &failure) || failure.Stage != "write_link" || failure.Outcome != "rolled_back" || tx.rollbacks != 1 {
		t.Fatalf("普通 DB 错误包装异常: %#v tx=%+v", err, tx)
	}

	// Commit 失败应升级为 unknown
	db, tx = openFakeDB(t)
	tx.commitErr = errors.New("commit failed")
	err = WriteStandalone(context.Background(), db, "link", false, func(*gorm.DB) error { return nil })
	if !errors.As(err, &failure) || failure.Stage != "commit" || failure.Outcome != "unknown" {
		t.Fatalf("Commit 失败期望 unknown: %#v", err)
	}
}

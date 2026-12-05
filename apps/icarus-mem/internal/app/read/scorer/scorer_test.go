package scorer

import (
	"math"
	"testing"
	"time"

	"github.com/pgvector/pgvector-go"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

func TestTokenizeAndScoreMemory(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	tokens := TokenizeQuery("PostgreSQL 事务隔离")
	if len(tokens) < 3 {
		t.Fatalf("中英文分词过少: %v", tokens)
	}

	d30 := float32(30)
	v := pgvector.NewVector([]float32{1, 0, 0})
	mWithVec := memory.Memory{
		Kind: "event", Status: "active", Tier: "short",
		Importance: 0.8, SourceTrust: 1.0, UseCount: 2, DecayDays: &d30, LastUsedAt: &now, Embedding: &v,
	}
	mNoVec := memory.Memory{
		Kind: "knowledge", Status: "active", Tier: "long",
		Importance: 0.8, SourceTrust: 1.0, UseCount: 2, DecayDays: &d30, LastUsedAt: &now, Embedding: nil,
	}

	qVec := pgvector.NewVector([]float32{1, 0, 0})

	// 1. 无 query 且无向量（bootstrap）：直接返回生命周期分
	bootScore, bd := ScoreMemory(mWithVec, "PostgreSQL 事务隔离", "", nil, nil, 0.7, 0.3, now)
	if math.Abs(bootScore-bd.Lifecycle) > 1e-9 || bootScore <= 0 {
		t.Fatalf("bootstrap 应直接返回生命周期分: score=%v bd=%+v", bootScore, bd)
	}

	// 2. 只有 query 无 query_embedding：不得被 0.7*0 稀释，直接按 text * lifecycle
	textOnlyScore, bdText := ScoreMemory(mWithVec, "PostgreSQL 事务隔离", "PostgreSQL 事务隔离", tokens, nil, 0.7, 0.3, now)
	if math.Abs(textOnlyScore-bdText.Lifecycle*bdText.Text) > 1e-9 || bdText.Text < 0.9 {
		t.Fatalf("无向量时不得稀释文本权重: score=%v bd=%+v", textOnlyScore, bdText)
	}

	// 3. 有向量 + 有 query：正常融合；而无向量记录 (knowledge) 优雅退化为 text * lifecycle
	vecTextScore, bdVT := ScoreMemory(mWithVec, "PostgreSQL 事务隔离", "PostgreSQL 事务隔离", tokens, &qVec, 0.7, 0.3, now)
	if math.Abs(bdVT.Vector-1.0) > 1e-9 || vecTextScore <= 0 {
		t.Fatalf("向量+文本融合打分异常: score=%v bd=%+v", vecTextScore, bdVT)
	}
	fallbackScore, bdFB := ScoreMemory(mNoVec, "PostgreSQL 事务隔离", "PostgreSQL 事务隔离", tokens, &qVec, 0.7, 0.3, now)
	if bdFB.Vector != 0 || math.Abs(fallbackScore-bdFB.Lifecycle*bdFB.Text) > 1e-9 {
		t.Fatalf("记录无向量时应优雅退化为纯文本×生命周期分: score=%v bd=%+v", fallbackScore, bdFB)
	}

	// 4. 自定义未归一化权重 (1, 1)：按 life * (w_vec*cos + w_text*text) 计算，不被权重和除小
	customVecScore, _ := ScoreMemory(mWithVec, "PostgreSQL", "PostgreSQL", []string{"postgresql", "事务"}, &qVec, 1.0, 1.0, now)
	customTextOnlyScore, _ := ScoreMemory(mNoVec, "PostgreSQL 事务", "PostgreSQL 事务", []string{"postgresql", "事务"}, &qVec, 1.0, 1.0, now)
	// mWithVec: cos=1.0, text=0.5 -> relevance = 1.0*1.0 + 1.0*0.5 = 1.5; mNoVec: text=1.0 -> relevance = 1.0
	if customVecScore <= customTextOnlyScore {
		t.Fatalf("自定义权重 (1,1) 应使 cos=1,text=0.5 高于无向量 text=1.0: vec=%v textOnly=%v", customVecScore, customTextOnlyScore)
	}
}

// Package scorer 实现生命周期打分、向量余弦计算与中英文词元文本相关性匹配。
package scorer

import (
	"math"
	"strings"
	"time"
	"unicode"

	"github.com/pgvector/pgvector-go"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/app/read/dto"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
)

// TokenizeQuery 将检索词切分为去重后的小写词元，兼顾英文单词与连续汉字 bigram。
func TokenizeQuery(query string) []string {
	trimmed := strings.TrimSpace(strings.ToLower(query))
	if trimmed == "" {
		return nil
	}
	seen := make(map[string]bool)
	tokens := make([]string, 0)
	add := func(tok string) {
		if tok != "" && !seen[tok] {
			seen[tok] = true
			tokens = append(tokens, tok)
		}
	}

	var wordBuf []rune
	var cjkBuf []rune
	flushWord := func() {
		if len(wordBuf) > 0 {
			add(string(wordBuf))
			wordBuf = wordBuf[:0]
		}
	}
	flushCJK := func() {
		if len(cjkBuf) == 0 {
			return
		}
		if len(cjkBuf) == 1 {
			add(string(cjkBuf))
		} else {
			add(string(cjkBuf))
			for i := 0; i < len(cjkBuf)-1; i++ {
				add(string(cjkBuf[i : i+2]))
			}
		}
		cjkBuf = cjkBuf[:0]
	}

	for _, r := range trimmed {
		switch {
		case unicode.Is(unicode.Han, r):
			flushWord()
			cjkBuf = append(cjkBuf, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-':
			flushCJK()
			wordBuf = append(wordBuf, r)
		default:
			flushWord()
			flushCJK()
		}
	}
	flushWord()
	flushCJK()
	return tokens
}

func LifecycleScore(m memory.Memory, now time.Time) float64 {
	pType := 0.50
	switch m.Kind {
	case "entity":
		pType = 0.70
	case "event":
		pType = 0.50
	case "knowledge":
		pType = 0.60
	case "rule":
		pType = 0.85
	}
	base := pType * float64(m.Importance) * float64(m.SourceTrust)
	if base < 0.05 {
		base = 0.05
	} else if base > 1.0 {
		base = 1.0
	}

	decay := 1.0
	if m.DecayDays != nil && *m.DecayDays > 0 {
		ref := m.CreatedAt
		if m.LastUsedAt != nil {
			ref = *m.LastUsedAt
		}
		days := now.Sub(ref).Hours() / 24.0
		if days < 0 {
			days = 0
		}
		decay = math.Pow(0.5, days/float64(*m.DecayDays))
	}

	boost := 1.0 + 0.1*math.Log1p(float64(m.UseCount))
	if boost > 1.5 {
		boost = 1.5
	}
	return base * decay * boost
}

func CosineSimilarity(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, normA, normB float64
	for i := range a {
		av := float64(a[i])
		bv := float64(b[i])
		dot += av * bv
		normA += av * av
		normB += bv * bv
	}
	if normA <= 0 || normB <= 0 {
		return 0
	}
	cos := dot / (math.Sqrt(normA) * math.Sqrt(normB))
	if cos <= 0 {
		return 0
	}
	if cos > 1 {
		return 1
	}
	return cos
}

func TextScore(doc string, query string, tokens []string) float64 {
	if len(tokens) == 0 && strings.TrimSpace(query) == "" {
		return 0
	}
	lowerDoc := strings.ToLower(doc)
	if lowerDoc == "" {
		return 0
	}
	matched := 0
	for _, tok := range tokens {
		if strings.Contains(lowerDoc, tok) {
			matched++
		}
	}
	ratio := 0.0
	if len(tokens) > 0 {
		ratio = float64(matched) / float64(len(tokens))
	}
	qLower := strings.TrimSpace(strings.ToLower(query))
	if qLower != "" && strings.Contains(lowerDoc, qLower) {
		ratio = math.Min(1.0, ratio+0.25)
	}
	if ratio > 1.0 {
		return 1.0
	}
	return ratio
}

func ScoreMemory(
	m memory.Memory,
	textDoc string,
	query string,
	tokens []string,
	queryVec *pgvector.Vector,
	vecWeight, textWeight float64,
	now time.Time,
) (float64, dto.ScoreBreakdown) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	life := LifecycleScore(m, now)
	hasQuery := strings.TrimSpace(query) != "" || len(tokens) > 0
	hasQueryVec := queryVec != nil && len(queryVec.Slice()) > 0
	hasMemVec := m.Embedding != nil && len(m.Embedding.Slice()) > 0

	if !hasQuery && !hasQueryVec {
		return life, dto.ScoreBreakdown{Lifecycle: life}
	}

	textScore := 0.0
	if hasQuery {
		textScore = TextScore(textDoc, query, tokens)
	}
	vecScore := 0.0
	vecUsable := hasQueryVec && hasMemVec && len(queryVec.Slice()) == len(m.Embedding.Slice())
	if vecUsable {
		vecScore = CosineSimilarity(queryVec.Slice(), m.Embedding.Slice())
	}

	var relevance float64
	switch {
	case vecUsable && hasQuery:
		relevance = vecWeight*vecScore + textWeight*textScore
	case vecUsable && !hasQuery:
		relevance = vecScore
	case hasQuery:
		relevance = textScore
	default:
		// 仅传入 query_embedding，但该记录自身无向量（或维度不一致）
		relevance = 0
	}
	return life * relevance, dto.ScoreBreakdown{
		Lifecycle: life,
		Vector:    vecScore,
		Text:      textScore,
	}
}

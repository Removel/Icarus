package dto

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"gorm.io/gorm"

	"github.com/Removel/Icarus/apps/icarus-mem/internal/apperr"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/knowledge"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/domain/memory"
	"github.com/Removel/Icarus/apps/icarus-mem/internal/platform/docstore"
)

const MaxKnowledgeUploadItems = 20

type RecordKnowledgeItemRequest struct {
	Ref          string   `json:"ref"`
	FileField    string   `json:"file_field"`
	Title        string   `json:"title"`
	Description  string   `json:"description"`
	Tags         []string `json:"tags"`
	Importance   *float32 `json:"importance"`
	SourceTrust  *float32 `json:"source_trust"`
	Source       string   `json:"source"`
	DocumentPath *string  `json:"document_path"`
}

type RecordKnowledgeRequest struct {
	ChannelID string          `json:"channel_id"`
	SourceRef string          `json:"source_ref"`
	Items     json.RawMessage `json:"items"`
	Links     json.RawMessage `json:"links"`

	decoded      bool
	decodedItems []RecordKnowledgeItemRequest
	decodedLinks []RecordLinkRequest
}

type RecordKnowledgeSummary struct {
	Title            string `json:"title"`
	DocumentPath     string `json:"document_path"`
	DocumentRevision string `json:"document_revision"`
	ContentHash      string `json:"content_hash"`
}

type RecordKnowledgeItemResponse struct {
	Ref       string                 `json:"ref"`
	MemoryID  uuid.UUID              `json:"memory_id"`
	Knowledge RecordKnowledgeSummary `json:"knowledge"`
}

type RecordKnowledgeResponse struct {
	Items       []RecordKnowledgeItemResponse `json:"items"`
	Links       []RecordLinkResultResponse    `json:"links"`
	Memberships []RecordMembershipResponse    `json:"memberships"`
}

type RecordKnowledgePreparedItem struct {
	Ref          string
	FileField    string
	ExplicitPath *string
	Memory       memory.Memory
	Detail       knowledge.Knowledge
}

type RecordKnowledgePreparedBatch struct {
	ChannelID uuid.UUID
	SourceRef string
	Items     []RecordKnowledgePreparedItem
	Links     []RecordLinkPlan
}

// DecodeRecordKnowledgeRequest 严格解码多文件知识上传的 metadata JSON。
func DecodeRecordKnowledgeRequest(data []byte) (*RecordKnowledgeRequest, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, recordDecodeError(io.EOF, "knowledge", nil, "metadata")
	}
	var req RecordKnowledgeRequest
	if err := DecodeStrictJSONObject(data, &req); err != nil {
		path := DecodeJSONErrorField(err)
		if path == "" {
			path = "metadata"
		}
		return nil, recordDecodeError(err, "knowledge", nil, path)
	}
	if err := req.decodeGroups(); err != nil {
		return nil, err
	}
	return &req, nil
}

func (r *RecordKnowledgeRequest) decodeGroups() error {
	r.decodedItems = nil
	r.decodedLinks = nil

	itemElems, itemNull, itemIssue := DecodeStrictRawSlice(r.Items, "knowledge", "metadata.items")
	if !itemNull {
		if itemIssue != nil {
			return &apperr.Error{
				Code: apperr.CodeInvalidRequestBody, Message: "创建请求格式错误", Cause: gorm.ErrInvalidData,
				Details: &CreateError{Stage: "decode", Outcome: "not_applied", Issues: []CreateIssue{*itemIssue}, Cause: gorm.ErrInvalidData},
			}
		}
		for i, elem := range itemElems {
			var item RecordKnowledgeItemRequest
			if err := DecodeStrictJSONObject(elem, &item); err != nil {
				idx := i
				return recordDecodeError(err, "knowledge", &idx, joinGroupFieldPath("metadata.items", i, DecodeJSONErrorField(err)))
			}
			r.decodedItems = append(r.decodedItems, item)
		}
	}

	linkElems, linkNull, linkIssue := DecodeStrictRawSlice(r.Links, "knowledge", "metadata.links")
	if !linkNull {
		if linkIssue != nil {
			return &apperr.Error{
				Code: apperr.CodeInvalidRequestBody, Message: "创建请求格式错误", Cause: gorm.ErrInvalidData,
				Details: &CreateError{Stage: "decode", Outcome: "not_applied", Issues: []CreateIssue{*linkIssue}, Cause: gorm.ErrInvalidData},
			}
		}
		for i, elem := range linkElems {
			item, subPath, err := DecodeStrictRecordLink(elem)
			if err != nil {
				idx := i
				return recordDecodeError(err, "link", &idx, joinGroupFieldPath("metadata.links", i, subPath))
			}
			r.decodedLinks = append(r.decodedLinks, item)
		}
	}

	r.decoded = true
	return nil
}

// Prepare 校验多文件知识元数据、file_field 唯一性、显式路径不冲突与跨文件联系。
func (r RecordKnowledgeRequest) Prepare(resolveDecay func(kind, tier string) *float32) (*RecordKnowledgePreparedBatch, error) {
	issues := make([]CreateIssue, 0)

	_, itemsNull, itemsIssue := DecodeStrictRawSlice(r.Items, "knowledge", "metadata.items")
	if itemsNull || itemsIssue != nil {
		if itemsIssue != nil {
			issues = append(issues, *itemsIssue)
		}
	}
	_, linksNull, linksIssue := DecodeStrictRawSlice(r.Links, "knowledge", "metadata.links")
	if linksNull || linksIssue != nil {
		if linksIssue != nil {
			issues = append(issues, *linksIssue)
		}
	}

	if !r.decoded && !itemsNull && itemsIssue == nil && !linksNull && linksIssue == nil {
		if err := r.decodeGroups(); err != nil {
			return nil, err
		}
	}

	channelID, sourceRef, topIssues := ValidateRecordTopContext(r.ChannelID, r.SourceRef, "knowledge")
	issues = append(issues, topIssues...)

	if !itemsNull && itemsIssue == nil {
		if len(r.decodedItems) == 0 || len(r.decodedItems) > MaxKnowledgeUploadItems {
			issues = append(issues, CreateIssue{
				ObjectType: "knowledge",
				Path:       "metadata.items",
				Reason:     fmt.Sprintf("单次请求必须上传 1 到 %d 个知识文件", MaxKnowledgeUploadItems),
				Suggestion: fmt.Sprintf("调整 items 数量至 1..%d", MaxKnowledgeUploadItems),
			})
		}
	}
	if !linksNull && linksIssue == nil && len(r.decodedLinks) > 100 {
		issues = append(issues, CreateIssue{
			ObjectType: "knowledge",
			Path:       "metadata.links",
			Reason:     "单次请求最多提交 100 条显式联系",
			Suggestion: "调整 links 数量至 100 条以内",
		})
	}

	seenRefs := make(map[string]int)
	seenFileFields := make(map[string]int)
	seenDocPaths := make(map[string]int)
	dupPathIssues := make([]CreateIssue, 0)
	localMeta := make(map[string]RecordNodeMeta)
	prepared := &RecordKnowledgePreparedBatch{
		ChannelID: channelID,
		SourceRef: sourceRef,
		Items:     make([]RecordKnowledgePreparedItem, 0, len(r.decodedItems)),
	}

	for i, item := range r.decodedItems {
		idx := i
		itemIssues := make([]CreateIssue, 0)
		addItem := func(subPath, reason, suggestion string) {
			itemIssues = append(itemIssues, CreateIssue{
				ObjectType: "knowledge",
				Index:      &idx,
				Path:       fmt.Sprintf("metadata.items[%d].%s", i, subPath),
				Reason:     reason,
				Suggestion: suggestion,
			})
		}

		refIssues, refOK := ValidateRecordRef(item.Ref, "knowledge", fmt.Sprintf("metadata.items[%d].ref", i), &idx, seenRefs)
		itemIssues = append(itemIssues, refIssues...)

		trimmedField := strings.TrimSpace(item.FileField)
		if trimmedField == "" || strings.ContainsRune(item.FileField, 0) {
			addItem("file_field", "必须提供非空白且无 NUL 的 file_field", "为该知识文件分配唯一的表单字段名")
		} else if trimmedField == "metadata" {
			addItem("file_field", "file_field 不能使用保留字段名 metadata", "使用如 file_0 等表单字段名")
		} else if _, dup := seenFileFields[trimmedField]; dup {
			addItem("file_field", "file_field 在本次请求内重复", "保证每个知识条目对应唯一的表单字段名")
		} else {
			seenFileFields[trimmedField] = i
		}

		for _, f := range []struct {
			name string
			val  string
		}{
			{"title", item.Title}, {"description", item.Description},
		} {
			if strings.TrimSpace(f.val) == "" {
				addItem(f.name, "必须提供非空白文本", "填写知识标题和摘要")
			}
			if strings.ContainsRune(f.val, 0) {
				addItem(f.name, "文本不能包含 NUL 字符", "移除不可存储的 NUL 字符")
			}
		}

		tags := make(pq.StringArray, 0, len(item.Tags))
		seenTags := make(map[string]bool, len(item.Tags))
		for _, tag := range item.Tags {
			if strings.ContainsRune(tag, 0) {
				addItem("tags", "标签不能包含 NUL 字符", "移除不可存储的 NUL 字符")
			}
			tag = strings.TrimSpace(tag)
			if tag != "" && !seenTags[tag] {
				tags = append(tags, tag)
				seenTags[tag] = true
			}
		}

		var explicitPath *string
		if item.DocumentPath != nil {
			normalized, err := docstore.NormalizePath(*item.DocumentPath)
			if err != nil {
				addItem("document_path", "必须提供有效的相对文档路径", "省略路径或提供非空且不越界、不占用保留目录的相对路径")
			} else if _, dup := seenDocPaths[normalized]; dup {
				dupPathIssues = append(dupPathIssues, CreateIssue{
					ObjectType: "knowledge",
					Index:      &idx,
					Path:       fmt.Sprintf("metadata.items[%d].document_path", i),
					Reason:     "批内存在重复的目标文档路径",
					Suggestion: "为每篇知识分配不同的 document_path 或省略以自动分配",
				})
			} else {
				seenDocPaths[normalized] = i
				clean := normalized
				explicitPath = &clean
			}
		}

		srcRefCopy := sourceRef
		metaReq := memory.MemoryCreateRequest{
			Kind: "knowledge", Tier: "long", Importance: item.Importance, SourceTrust: item.SourceTrust,
			Source: strings.TrimSpace(item.Source), SourceRef: &srcRefCopy,
			DecayDays: json.RawMessage("null"),
		}
		for _, metaIssue := range validateCreateMetadata(metaReq) {
			metaIssue.Index = &idx
			metaIssue.Path = fmt.Sprintf("metadata.items[%d].%s", i, metaIssue.Path)
			itemIssues = append(itemIssues, metaIssue)
		}

		issues = append(issues, itemIssues...)
		if refOK {
			localMeta[strings.TrimSpace(item.Ref)] = RecordNodeMeta{Kind: "knowledge"}
		}
		if len(itemIssues) == 0 {
			mem, err := metaReq.Model()
			if err != nil {
				addItem("", "元数据转换失败", "检查评分与来源字段格式")
				continue
			}
			mem.Status = "active"
			mem.DecayDays = applyDecayPolicy(resolveDecay, "knowledge", "long")
			prepared.Items = append(prepared.Items, RecordKnowledgePreparedItem{
				Ref:          strings.TrimSpace(item.Ref),
				FileField:    trimmedField,
				ExplicitPath: explicitPath,
				Memory:       *mem,
				Detail: knowledge.Knowledge{
					Title:       strings.TrimSpace(item.Title),
					Description: strings.TrimSpace(item.Description),
					Tags:        tags,
				},
			})
		}
	}

	var dupLinkErr *CreateError
	if !linksNull && linksIssue == nil {
		plans, linkErr := ValidateRecordLinks(r.decodedLinks, "metadata.links", localMeta, true, true)
		if linkErr != nil {
			if errors.Is(linkErr.Cause, gorm.ErrDuplicatedKey) {
				dupLinkErr = linkErr
			} else {
				issues = append(issues, linkErr.Issues...)
			}
		} else {
			prepared.Links = plans
		}
	}

	if len(issues) > 0 {
		return nil, &CreateError{
			Stage: "validate", Outcome: "not_applied", Issues: issues, Cause: gorm.ErrInvalidData,
		}
	}
	if len(dupPathIssues) > 0 {
		return nil, apperr.WithDetails(
			apperr.New(apperr.CodeResourceConflict, "目标文档路径重复", gorm.ErrDuplicatedKey),
			&CreateError{Stage: "validate", Outcome: "not_applied", Issues: dupPathIssues, Cause: gorm.ErrDuplicatedKey},
		)
	}
	if dupLinkErr != nil {
		return nil, apperr.WithDetails(
			apperr.New(apperr.CodeResourceConflict, "关系已存在", gorm.ErrDuplicatedKey),
			dupLinkErr,
		)
	}
	return prepared, nil
}

package graphql

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/approval"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/asset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaign"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/channelconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/creativevariant"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/publicationattempt"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/release"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/product"
)

// NodeType names an explicitly opted-in GraphQL Relay Node type.
type NodeType string

const (
	NodeScheduledPost      NodeType = "ScheduledPost"
	NodeChannelConnection  NodeType = "ChannelConnection"
	NodePublicationAttempt NodeType = "PublicationAttempt"
	NodeCreativeVariant    NodeType = "CreativeVariant"
	NodeApproval           NodeType = "Approval"
	NodeAsset              NodeType = "Asset"
	NodeCampaign           NodeType = "Campaign"
	NodeRelease            NodeType = "Release"

	maxGlobalIDLen = 256
)

// allowedNodeTables is the strict allowlist mapping the 8 curated GraphQL
// Relay Node types to their Ent SQL table names. Any entity type outside this
// map is rejected by DecodeGlobalID before touching the database.
var allowedNodeTables = map[NodeType]string{
	NodeScheduledPost:      scheduledpost.Table,
	NodeChannelConnection:  channelconnection.Table,
	NodePublicationAttempt: publicationattempt.Table,
	NodeCreativeVariant:    creativevariant.Table,
	NodeApproval:           approval.Table,
	NodeAsset:              asset.Table,
	NodeCampaign:           campaign.Table,
	NodeRelease:            release.Table,
}

// AllowedNodeTypes returns a copy of the allowed Relay Node types -> SQL table map.
func AllowedNodeTypes() map[NodeType]string {
	out := make(map[NodeType]string, len(allowedNodeTables))
	for k, v := range allowedNodeTables {
		out[k] = v
	}
	return out
}

// EncodeGlobalID encodes a typed Relay Global ID as unpadded URL-safe base64 of
// "<EntityType>:<rawID>".
func EncodeGlobalID(entityType NodeType, rawID string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(string(entityType) + ":" + rawID))
}

// DecodeGlobalID decodes a Relay Global ID into its verified NodeType, Ent SQL
// table name, and raw database ID. Unknown or non-opted-in entity types and
// malformed payloads fail closed with product.ErrInvalidInput.
func DecodeGlobalID(encoded string) (NodeType, string, string, error) {
	if encoded == "" || len(encoded) > maxGlobalIDLen {
		return "", "", "", fmt.Errorf("%w: invalid global ID", product.ErrInvalidInput)
	}
	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", "", "", fmt.Errorf("%w: invalid global ID encoding", product.ErrInvalidInput)
	}
	typeStr, rawID, ok := strings.Cut(string(decoded), ":")
	if !ok || typeStr == "" || rawID == "" || strings.ContainsRune(rawID, 0) {
		return "", "", "", fmt.Errorf("%w: malformed global ID", product.ErrInvalidInput)
	}
	nodeType := NodeType(typeStr)
	table, allowed := allowedNodeTables[nodeType]
	if !allowed {
		return "", "", "", fmt.Errorf("%w: unsupported node type %q", product.ErrInvalidInput, typeStr)
	}
	return nodeType, table, rawID, nil
}

// DecodeGlobalIDFor decodes a Relay Global ID and asserts it belongs to expected.
func DecodeGlobalIDFor(expected NodeType, encoded string) (string, error) {
	nodeType, _, rawID, err := DecodeGlobalID(encoded)
	if err != nil {
		return "", err
	}
	if nodeType != expected {
		return "", fmt.Errorf("%w: expected %s ID, got %s", product.ErrInvalidInput, expected, nodeType)
	}
	return rawID, nil
}

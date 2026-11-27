package accounting

import (
	"context"

	"agentaccount/document"
)

type PDFAssetResolver interface {
	ResolveCompanyAsset(context.Context, string, string) (document.AssetImage, error)
}

func resolvePDFAssets(ctx context.Context, companyID, logoID, signatureID, stampID string, resolver PDFAssetResolver) (document.DocumentAssets, error) {
	var result document.DocumentAssets
	if resolver == nil {
		return result, nil
	}
	assets := []struct {
		id          string
		destination *document.AssetImage
	}{{logoID, &result.Logo}, {signatureID, &result.Signature}, {stampID, &result.Stamp}}
	for _, asset := range assets {
		if asset.id == "" {
			continue
		}
		image, err := resolver.ResolveCompanyAsset(ctx, companyID, asset.id)
		if err != nil {
			return document.DocumentAssets{}, err
		}
		*asset.destination = image
	}
	return result, nil
}

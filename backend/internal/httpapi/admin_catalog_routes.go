package httpapi

import "net/http"

func registerAdminCatalogToolRoutes(mux *http.ServeMux, adminAPI adminHandlers, storage productPhotoStorage) {
	mux.HandleFunc("POST /api/v1/admin/plant-offers", plantOffersHandler(adminAPI))
	mux.HandleFunc("GET /api/v1/admin/bundle-options", bundleOptionsHandler(adminAPI))
	mux.HandleFunc("GET /api/v1/admin/products/{id}", adminAPI.products)
	mux.HandleFunc("POST /api/v1/admin/products/{id}/editor-uploads", productPhotoHandler(adminAPI, storage, true))
	mux.HandleFunc("POST /api/v1/admin/products/{id}/editor-price-preview", editorPricePreviewHandler(adminAPI))
	mux.HandleFunc("POST /api/v1/admin/products/{id}/editor-commit", editorCommitHandler(adminAPI))
	mux.HandleFunc("GET /api/v1/admin/products/{id}/editor-commits/{saveId}", editorReceiptHandler(adminAPI))
	mux.HandleFunc("GET /api/v1/admin/products/{productId}/editor-prices", editorPricesHandler(adminAPI))
	mux.HandleFunc("POST /api/v1/admin/products/{productId}/editor-prices/{priceId}/approve", editorPriceMutationHandler(adminAPI, false))
	mux.HandleFunc("POST /api/v1/admin/products/{productId}/editor-prices/{priceId}/retry", editorPriceMutationHandler(adminAPI, true))
	mux.HandleFunc("GET /api/v1/admin/products/{id}/media", listProductMediaHandler(adminAPI))
	mux.HandleFunc("POST /api/v1/admin/products/{id}/media", editorVersionResponse(uploadProductMediaHandler(adminAPI, storage)))
	mux.HandleFunc("POST /api/v1/admin/products/{id}/media/copy", editorVersionResponse(copyProductMediaHandler(adminAPI)))
	mux.HandleFunc("DELETE /api/v1/admin/products/{id}/media/{mediaId}", editorVersionResponse(deleteProductMediaHandler(adminAPI)))
	mux.HandleFunc("PATCH /api/v1/admin/products/{id}/media/{mediaId}/primary", editorVersionResponse(primaryProductMediaHandler(adminAPI)))

	mux.HandleFunc("GET /api/v1/admin/variants/{id}/media", listVariantMediaHandler(adminAPI))
	mux.HandleFunc("POST /api/v1/admin/variants/{id}/media", editorVersionResponse(uploadVariantMediaHandler(adminAPI, storage)))
	mux.HandleFunc("POST /api/v1/admin/variants/{id}/media/copy", editorVersionResponse(copyVariantMediaHandler(adminAPI)))
	mux.HandleFunc("DELETE /api/v1/admin/variants/{id}/media/{mediaId}", editorVersionResponse(deleteVariantMediaHandler(adminAPI)))
	mux.HandleFunc("PATCH /api/v1/admin/variants/{id}/media/{mediaId}/primary", editorVersionResponse(primaryVariantMediaHandler(adminAPI)))

	mux.HandleFunc("GET /api/v1/admin/attributes", attributeDefinitionsHandler(adminAPI))
	mux.HandleFunc("POST /api/v1/admin/attributes", attributeDefinitionsHandler(adminAPI))
	mux.HandleFunc("PATCH /api/v1/admin/attributes/{attributeId}", attributeDefinitionHandler(adminAPI))
	mux.HandleFunc("DELETE /api/v1/admin/attributes/{attributeId}", attributeDefinitionHandler(adminAPI))

	mux.HandleFunc("GET /api/v1/admin/categories/{id}/effective-attributes", effectiveCategoryAttributesHandler(adminAPI))
	mux.HandleFunc("PUT /api/v1/admin/categories/{id}/attributes/{attributeId}", categoryAttributeAssignmentHandler(adminAPI))
	mux.HandleFunc("DELETE /api/v1/admin/categories/{id}/attributes/{attributeId}", categoryAttributeAssignmentHandler(adminAPI))

	mux.HandleFunc("GET /api/v1/admin/products/{id}/variants", productVariantsHandler(adminAPI))
	mux.HandleFunc("GET /api/v1/admin/products/links", productLinksHandler(adminAPI))
	mux.HandleFunc("PATCH /api/v1/admin/variants/{variantId}/marketplace-scope", variantMarketplaceScopeHandler(adminAPI))
	mux.HandleFunc("GET /api/v1/admin/saby/link-candidates", sabyLinkCandidatesHandler(adminAPI))
	mux.HandleFunc("POST /api/v1/admin/variants/{variantId}/saby-link", linkVariantToSabyHandler(adminAPI))
	mux.HandleFunc("POST /api/v1/admin/variants/{variantId}/saby-relink", rebindVariantToSabyHandler(adminAPI))
	mux.HandleFunc("POST /api/v1/admin/products/{id}/variants", productVariantsHandler(adminAPI))

	mux.HandleFunc("GET /api/v1/admin/catalog-filters", catalogFiltersHandler(adminAPI))
	mux.HandleFunc("POST /api/v1/admin/catalog-filters", catalogFiltersHandler(adminAPI))
	mux.HandleFunc("PATCH /api/v1/admin/catalog-filters/{filterId}", catalogFilterHandler(adminAPI))
	mux.HandleFunc("DELETE /api/v1/admin/catalog-filters/{filterId}", catalogFilterHandler(adminAPI))

	mux.HandleFunc("PUT /api/v1/admin/products/{id}/collections/{collectionId}", editorVersionResponse(productCollectionHandler(adminAPI)))
	mux.HandleFunc("GET /api/v1/admin/collection-definitions", collectionDefinitionsHandler(adminAPI))
	mux.HandleFunc("POST /api/v1/admin/collection-definitions/preview", collectionPreviewHandler(adminAPI))
	mux.HandleFunc("POST /api/v1/admin/collection-definitions", collectionDefinitionsHandler(adminAPI))
	mux.HandleFunc("POST /api/v1/admin/collection-definitions/with-cover", createCollectionWithCoverHandler(adminAPI, storage))
	mux.HandleFunc("PUT /api/v1/admin/collection-definitions/order", collectionDefinitionsOrderHandler(adminAPI))
	mux.HandleFunc("PUT /api/v1/admin/collection-definitions/{id}", collectionDefinitionHandler(adminAPI))
	mux.HandleFunc("DELETE /api/v1/admin/collection-definitions/{id}", collectionDefinitionHandler(adminAPI))
	mux.HandleFunc("POST /api/v1/admin/collection-definitions/{id}/cover", uploadCollectionCoverHandler(adminAPI, storage))
}

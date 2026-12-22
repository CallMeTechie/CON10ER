package server

import (
	"context"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/store"
)

func (h *handlers) describeCloudPlaces(context.Context, store.CloudTenant, *api.CloudWorkspace) error {
	return nil
}

func (h *handlers) cloudKeepsHost(context.Context, store.Environment) error { return nil }

func (h *handlers) CloudAddressAvailable(context.Context, api.CloudAddressAvailableRequestObject) (api.CloudAddressAvailableResponseObject, error) {
	return nil, errNotFound
}
func (h *handlers) ListCloudHosts(context.Context, api.ListCloudHostsRequestObject) (api.ListCloudHostsResponseObject, error) {
	return nil, errNotFound
}
func (h *handlers) AddCloudHost(context.Context, api.AddCloudHostRequestObject) (api.AddCloudHostResponseObject, error) {
	return nil, errNotFound
}
func (h *handlers) CheckCloudHost(context.Context, api.CheckCloudHostRequestObject) (api.CheckCloudHostResponseObject, error) {
	return nil, errNotFound
}
func (h *handlers) UpdateCloudHost(context.Context, api.UpdateCloudHostRequestObject) (api.UpdateCloudHostResponseObject, error) {
	return nil, errNotFound
}
func (h *handlers) RemoveCloudHost(context.Context, api.RemoveCloudHostRequestObject) (api.RemoveCloudHostResponseObject, error) {
	return nil, errNotFound
}
func (h *handlers) GetCloudSettings(context.Context, api.GetCloudSettingsRequestObject) (api.GetCloudSettingsResponseObject, error) {
	return nil, errNotFound
}
func (h *handlers) UpdateCloudSettings(context.Context, api.UpdateCloudSettingsRequestObject) (api.UpdateCloudSettingsResponseObject, error) {
	return nil, errNotFound
}
func (h *handlers) ListCloudStackBackups(context.Context, api.ListCloudStackBackupsRequestObject) (api.ListCloudStackBackupsResponseObject, error) {
	return nil, errNotFound
}
func (h *handlers) RestoreCloudStackBackup(context.Context, api.RestoreCloudStackBackupRequestObject) (api.RestoreCloudStackBackupResponseObject, error) {
	return nil, errNotFound
}

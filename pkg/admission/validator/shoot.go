// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package validator

import (
	"context"
	"fmt"
	"net"
	"reflect"

	extensionswebhook "github.com/gardener/gardener/extensions/pkg/webhook"
	gardencorehelper "github.com/gardener/gardener/pkg/api/core/helper"
	"github.com/gardener/gardener/pkg/apis/core"
	securityv1alpha1 "github.com/gardener/gardener/pkg/apis/security/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	provideralicloud "github.com/gardener/gardener-extension-provider-alicloud/pkg/alicloud"
	"github.com/gardener/gardener-extension-provider-alicloud/pkg/apis/alicloud"
	alicloudvalidation "github.com/gardener/gardener-extension-provider-alicloud/pkg/apis/alicloud/validation"
	"github.com/gardener/gardener-extension-provider-alicloud/pkg/controller/infrastructure/infraflow/aliclient"
)

var (
	fldPath            = field.NewPath("spec")
	networkingFldPath  = fldPath.Child("networking")
	providerFldPath    = fldPath.Child("provider")
	infraConfigFldPath = providerFldPath.Child("infrastructureConfig")
	cpConfigFldPath    = providerFldPath.Child("controlPlaneConfig")
	workersFldPath     = providerFldPath.Child("workers")
)

// NewShootValidator returns a new instance of a shoot validator.
func NewShootValidator(mgr manager.Manager) extensionswebhook.Validator {
	return &shoot{
		decoder:        serializer.NewCodecFactory(mgr.GetScheme(), serializer.EnableStrict).UniversalDecoder(),
		lenientDecoder: serializer.NewCodecFactory(mgr.GetScheme()).UniversalDecoder(),
		apiReader:      mgr.GetAPIReader(),
		newActorFn:     aliclient.NewActorFromAuthConfig,
	}
}

// NewShootValidatorWithActorFn creates a shoot validator with a custom actor constructor, for testing.
func NewShootValidatorWithActorFn(mgr manager.Manager, fn func(auth provideralicloud.AuthConfig, region, sessionName string) (aliclient.Actor, error)) extensionswebhook.Validator {
	return &shoot{
		decoder:        serializer.NewCodecFactory(mgr.GetScheme(), serializer.EnableStrict).UniversalDecoder(),
		lenientDecoder: serializer.NewCodecFactory(mgr.GetScheme()).UniversalDecoder(),
		apiReader:      mgr.GetAPIReader(),
		newActorFn:     fn,
	}
}

type shoot struct {
	decoder        runtime.Decoder
	lenientDecoder runtime.Decoder
	apiReader      client.Reader
	newActorFn     func(auth provideralicloud.AuthConfig, region, sessionName string) (aliclient.Actor, error)
}

// Validate validates the given shoot object.
func (s *shoot) Validate(ctx context.Context, newObject, oldObject client.Object) error {
	shoot, ok := newObject.(*core.Shoot)
	if !ok {
		return fmt.Errorf("wrong object type %T", newObject)
	}

	// skip validation if it's a workerless Shoot
	if gardencorehelper.IsWorkerless(shoot) {
		return nil
	}

	if oldObject != nil {
		oldShoot, ok := oldObject.(*core.Shoot)
		if !ok {
			return fmt.Errorf("wrong object type %T for old object", oldObject)
		}
		return s.validateShootUpdate(ctx, oldShoot, shoot)
	}

	return s.validateShootCreation(ctx, shoot)
}

func (s *shoot) validateShoot(_ context.Context, shoot *core.Shoot, infraConfig *alicloud.InfrastructureConfig, cpConfig *alicloud.ControlPlaneConfig) error {
	if infraConfig != nil {
		// Provider validation
		if errList := alicloudvalidation.ValidateInfrastructureConfig(infraConfig, shoot.Spec.Networking, shoot.Spec.Region); len(errList) != 0 {
			return errList.ToAggregate()
		}
		// Shoot workers
		if errList := alicloudvalidation.ValidateWorkers(shoot.Spec.Provider.Workers, infraConfig.Networks.Zones, workersFldPath); len(errList) != 0 {
			return errList.ToAggregate()
		}
	}
	if cpConfig != nil {
		if errList := alicloudvalidation.ValidateControlPlaneConfig(cpConfig, shoot.Spec.Kubernetes.Version, cpConfigFldPath); len(errList) != 0 {
			return errList.ToAggregate()
		}
	}

	return nil
}

func (s *shoot) validateShootUpdate(ctx context.Context, oldShoot, shoot *core.Shoot) error {
	// Decode the new infrastructure config
	infraConfig, err := checkAndDecodeInfrastructureConfig(s.decoder, shoot.Spec.Provider.InfrastructureConfig, infraConfigFldPath)
	if err != nil {
		return err
	}

	// Decode the old infrastructure config
	oldInfraConfig, err := checkAndDecodeInfrastructureConfig(s.lenientDecoder, oldShoot.Spec.Provider.InfrastructureConfig, infraConfigFldPath)
	if err != nil {
		return err
	}

	// Decode the new controlplane config
	var cpConfig *alicloud.ControlPlaneConfig
	if shoot.Spec.Provider.ControlPlaneConfig != nil {
		// We use "lenientDecoder" because the "zone" field of "ControlPlaneConfig" was removed with https://github.com/gardener/gardener-extension-provider-alicloud/pull/64
		// but still Shoots in Gardener environments may contain the legacy "zone" field.
		// We cannot use strict "decoder" because it will complain that the "zone" field is specified but it is actually an invalid.
		// Let's use "lenientDecoder" for now to make the migration smoother for such Shoots.
		// TODO: consider enabling the strict "decoder" in a future release.
		cpConfig, err = decodeControlPlaneConfig(s.lenientDecoder, shoot.Spec.Provider.ControlPlaneConfig, cpConfigFldPath)
		if err != nil {
			return err
		}
	}

	if !reflect.DeepEqual(oldInfraConfig, infraConfig) {
		goneVSwitches, err := s.computeGoneVSwitches(ctx, shoot, oldInfraConfig, infraConfig)
		if err != nil {
			return err
		}
		if errList := alicloudvalidation.ValidateInfrastructureConfigUpdate(oldInfraConfig, infraConfig, shoot.Spec.Provider.Workers, goneVSwitches); len(errList) != 0 {
			return errList.ToAggregate()
		}
		if errList := validateZoneRetirementSequence(oldShoot, oldInfraConfig, infraConfig); len(errList) != 0 {
			return errList.ToAggregate()
		}
	}

	if errList := alicloudvalidation.ValidateWorkersUpdate(oldShoot.Spec.Provider.Workers, shoot.Spec.Provider.Workers, providerFldPath.Child("workers")); len(errList) != 0 {
		return errList.ToAggregate()
	}

	if errList := alicloudvalidation.ValidateNetworkingUpdate(oldShoot.Spec.Networking, shoot.Spec.Networking, networkingFldPath); len(errList) != 0 {
		return errList.ToAggregate()
	}

	if err := s.validateShoot(ctx, shoot, infraConfig, cpConfig); err != nil {
		return err
	}

	// Only check newly added zones against existing vswitches in the VPC.
	if infraConfig != nil && infraConfig.Networks.VPC.ID != nil {
		newZones := infraConfig.Networks.Zones
		oldZones := oldInfraConfig.Networks.Zones
		if len(newZones) > len(oldZones) {
			if err := s.validateVSwitchCIDRConflict(ctx, shoot, *infraConfig.Networks.VPC.ID, newZones[len(oldZones):], len(oldZones)); err != nil {
				return err
			}
		}
	}

	if errList := s.validateDNS(ctx, shoot); len(errList) != 0 {
		return errList.ToAggregate()
	}

	return nil
}

// validateZoneRetirementSequence prevents an irreversible retirement request from blocking the
// worker reconciliation that must remove the target zone's Machines first.
func validateZoneRetirementSequence(oldShoot *core.Shoot, oldConfig, newConfig *alicloud.InfrastructureConfig) field.ErrorList {
	allErrs := field.ErrorList{}
	zonesPath := infraConfigFldPath.Child("networks", "zones")
	previousReconciliationSucceeded :=
		oldShoot.Status.ObservedGeneration == oldShoot.Generation &&
			oldShoot.Status.LastOperation != nil &&
			oldShoot.Status.LastOperation.State == core.LastOperationStateSucceeded

	for i := range oldConfig.Networks.Zones {
		if i >= len(newConfig.Networks.Zones) || oldConfig.Networks.Zones[i].Retired || !newConfig.Networks.Zones[i].Retired {
			continue
		}

		zoneName := oldConfig.Networks.Zones[i].Name
		path := zonesPath.Index(i).Child("retired")
		if alicloudvalidation.ZoneReferencedByWorkers(zoneName, oldShoot.Spec.Provider.Workers) {
			allErrs = append(allErrs, field.Forbidden(path,
				"remove worker pools using this zone in an earlier update and wait for reconciliation to complete before retiring it"))
			continue
		}
		if !previousReconciliationSucceeded {
			allErrs = append(allErrs, field.Forbidden(path,
				"wait for the previous Shoot reconciliation to complete successfully before retiring a zone"))
		}
	}
	return allErrs
}

func (s *shoot) validateShootCreation(ctx context.Context, shoot *core.Shoot) error {
	// Decode the infrastructure config
	infraConfig, err := checkAndDecodeInfrastructureConfig(s.decoder, shoot.Spec.Provider.InfrastructureConfig, infraConfigFldPath)
	if err != nil {
		return err
	}

	// Retirement is requested by updating an existing Shoot, not during creation.
	var retirementErrs field.ErrorList
	for i, zone := range infraConfig.Networks.Zones {
		if zone.Retired {
			retirementErrs = append(retirementErrs, field.Forbidden(infraConfigFldPath.Child("networks", "zones").Index(i).Child("retired"),
				"zone cannot be retired at shoot creation; create the shoot with the zone active and request retirement in a later update"))
		}
	}
	if len(retirementErrs) > 0 {
		return retirementErrs.ToAggregate()
	}

	// Decode the controlplane config
	var cpConfig *alicloud.ControlPlaneConfig
	if shoot.Spec.Provider.ControlPlaneConfig != nil {
		// TODO: consider enabling the strict "decoder" in a future release (see above).
		cpConfig, err = decodeControlPlaneConfig(s.lenientDecoder, shoot.Spec.Provider.ControlPlaneConfig, cpConfigFldPath)
		if err != nil {
			return err
		}
	}

	if err := s.validateShoot(ctx, shoot, infraConfig, cpConfig); err != nil {
		return err
	}

	if errList := alicloudvalidation.ValidateNetworking(shoot.Spec.Networking, networkingFldPath); len(errList) != 0 {
		return errList.ToAggregate()
	}

	if errList := s.validateDNS(ctx, shoot); len(errList) != 0 {
		return errList.ToAggregate()
	}

	return nil
}

// computeGoneVSwitches calls the Alicloud API to check which old WorkersVSwitchIDs no longer exist,
// returning their IDs as a set. Only zones where WorkersVSwitchID changed are checked.
// Returns fail-closed: API errors are surfaced as field.InternalError.
func (s *shoot) computeGoneVSwitches(ctx context.Context, shoot *core.Shoot, oldConfig, newConfig *alicloud.InfrastructureConfig) ([]string, error) {
	var gone []string
	zonesPath := infraConfigFldPath.Child("networks", "zones")

	// Zones are append-only (ValidateNetworkZonesConfig forbids removal), so oldConfig and newConfig
	// zones share the same indices — iterating oldConfig and accessing newConfig[i] is safe.
	type vswCheck struct {
		zoneIdx      int
		oldVSwitchID string
	}
	var checks []vswCheck
	for i := range oldConfig.Networks.Zones {
		if i >= len(newConfig.Networks.Zones) {
			break
		}
		oldZone, newZone := oldConfig.Networks.Zones[i], newConfig.Networks.Zones[i]
		// Retirement freezes the resource configuration; an API lookup cannot permit this change.
		if oldZone.Retired || newZone.Retired {
			continue
		}
		if oldZone.WorkersVSwitchID == nil || newZone.WorkersVSwitchID == nil {
			continue
		}
		if *oldZone.WorkersVSwitchID == *newZone.WorkersVSwitchID {
			continue
		}
		checks = append(checks, vswCheck{i, *oldZone.WorkersVSwitchID})
	}
	if len(checks) == 0 {
		return gone, nil
	}

	authConfig, err := s.getAuthConfig(ctx, shoot)
	if err != nil {
		return nil, field.InternalError(infraConfigFldPath,
			fmt.Errorf("could not get credentials for BYO VSwitch check: %w", err))
	}
	actor, err := s.newActorFn(*authConfig, shoot.Spec.Region, provideralicloud.BuildSessionName(shoot.Namespace))
	if err != nil {
		return nil, field.InternalError(infraConfigFldPath,
			fmt.Errorf("could not create Alicloud actor for BYO VSwitch check: %w", err))
	}

	for _, c := range checks {
		vsw, err := actor.GetVSwitch(ctx, c.oldVSwitchID)
		if err != nil {
			return nil, field.InternalError(
				zonesPath.Index(c.zoneIdx).Child("workersVSwitchID"),
				fmt.Errorf("GetVSwitch %s failed: %w", c.oldVSwitchID, err))
		}
		if vsw == nil {
			gone = append(gone, c.oldVSwitchID)
		}
	}

	return gone, nil
}

// validateVSwitchCIDRConflict queries all existing vswitches in the given VPC and checks whether
// any of the supplied zones' worker CIDRs overlap with an existing vswitch's CIDR block.
// startIndex is the position of zonesToCheck[0] within the full zones slice, used for correct field paths.
func (s *shoot) validateVSwitchCIDRConflict(ctx context.Context, shoot *core.Shoot, vpcID string, zonesToCheck []alicloud.Zone, startIndex int) error {
	authConfig, err := s.getAuthConfig(ctx, shoot)
	if err != nil {
		return field.InternalError(infraConfigFldPath, fmt.Errorf("could not get Alicloud credentials: %w", err))
	}

	actor, err := s.newActorFn(*authConfig, shoot.Spec.Region, provideralicloud.BuildSessionName(shoot.Namespace))
	if err != nil {
		return field.InternalError(infraConfigFldPath, fmt.Errorf("could not create Alicloud client: %w", err))
	}

	existingVSwitches, err := actor.FindVSwitchesByVPC(ctx, vpcID)
	if err != nil {
		return field.InternalError(infraConfigFldPath, fmt.Errorf("could not list vswitches in VPC %s: %w", vpcID, err))
	}

	allErrs := field.ErrorList{}
	zonesPath := field.NewPath("networks", "zones")
	for i, zone := range zonesToCheck {
		workerCIDR := zone.Workers
		if workerCIDR == "" {
			workerCIDR = zone.Worker
		}
		if workerCIDR == "" {
			continue
		}
		fldPath := zonesPath.Index(startIndex + i).Child("workers")
		_, netA, err := net.ParseCIDR(workerCIDR)
		if err != nil {
			continue
		}
		for _, vsw := range existingVSwitches {
			_, netB, err := net.ParseCIDR(vsw.CidrBlock)
			if err != nil {
				continue
			}
			if netA.Contains(netB.IP) || netB.Contains(netA.IP) {
				allErrs = append(allErrs, field.Invalid(fldPath, workerCIDR,
					fmt.Sprintf("conflicts with existing vswitch %s (%s) in VPC %s", vsw.VSwitchId, vsw.CidrBlock, vpcID)))
			}
		}
	}
	return allErrs.ToAggregate()
}

// validateDNS validates that all alicloud-dns DNS providers with a credentialsRef that points to
// a WorkloadIdentity contain a valid WI config (OIDCProviderARN, RoleARN).
func (s *shoot) validateDNS(ctx context.Context, shoot *core.Shoot) field.ErrorList {
	allErrs := field.ErrorList{}
	if shoot.Spec.DNS == nil {
		return allErrs
	}
	for i, provider := range shoot.Spec.DNS.Providers {
		if provider.Type == nil || *provider.Type != "alicloud-dns" || provider.CredentialsRef == nil {
			continue
		}
		fldPath := field.NewPath("spec", "dns", "providers").Index(i).Child("credentialsRef")
		ref := provider.CredentialsRef
		switch {
		case ref.APIVersion == corev1.SchemeGroupVersion.String() && ref.Kind == "Secret":
			// no additional validation needed for AK/SK secrets
		case ref.APIVersion == securityv1alpha1.SchemeGroupVersion.String() && ref.Kind == "WorkloadIdentity":
			wi := &securityv1alpha1.WorkloadIdentity{}
			if err := s.apiReader.Get(ctx, client.ObjectKey{Name: ref.Name}, wi); err != nil {
				allErrs = append(allErrs, field.InternalError(fldPath, err))
				continue
			}
			allErrs = append(allErrs, ValidateWorkloadIdentity(wi, nil, fldPath)...)
		default:
			allErrs = append(allErrs, field.NotSupported(fldPath, ref.APIVersion+", Kind="+ref.Kind,
				[]string{
					corev1.SchemeGroupVersion.String() + ", Kind=Secret",
					securityv1alpha1.SchemeGroupVersion.String() + ", Kind=WorkloadIdentity",
				}))
		}
	}
	return allErrs
}

// getAuthConfig retrieves Alicloud AuthConfig from the secret referenced by the shoot's
// SecretBinding or CredentialsBinding.
func (s *shoot) getAuthConfig(ctx context.Context, shoot *core.Shoot) (*provideralicloud.AuthConfig, error) {
	var secretRef corev1.SecretReference

	switch {
	case shoot.Spec.SecretBindingName != nil:
		secretBinding := &core.SecretBinding{}
		if err := s.apiReader.Get(ctx, client.ObjectKey{Namespace: shoot.Namespace, Name: *shoot.Spec.SecretBindingName}, secretBinding); err != nil {
			return nil, err
		}
		secretRef = secretBinding.SecretRef

	case shoot.Spec.CredentialsBindingName != nil:
		credentialsBinding := &securityv1alpha1.CredentialsBinding{}
		if err := s.apiReader.Get(ctx, client.ObjectKey{Namespace: shoot.Namespace, Name: *shoot.Spec.CredentialsBindingName}, credentialsBinding); err != nil {
			return nil, err
		}
		secretRef = corev1.SecretReference{
			Namespace: credentialsBinding.CredentialsRef.Namespace,
			Name:      credentialsBinding.CredentialsRef.Name,
		}

	default:
		return nil, fmt.Errorf("shoot has neither secretBindingName nor credentialsBindingName")
	}

	secret := &corev1.Secret{}
	if err := s.apiReader.Get(ctx, client.ObjectKey{Namespace: secretRef.Namespace, Name: secretRef.Name}, secret); err != nil {
		return nil, err
	}
	return provideralicloud.ReadAuthConfig(secret, false)
}

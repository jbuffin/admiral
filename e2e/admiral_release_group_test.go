//go:build packaging

package e2e

import "testing"

// One group runs every release test in turn, since make release rebuilds web/dist in the checkout.
// This file's name sorts first, so the group tends to start first, clear of the tests with tight read limits.
func TestPackagingReleaseBuilds(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"S1_ReleaseTarball", packagingS1_ReleaseTarball},
		{"S1_BinariesAreStampedAndBuiltForTheirTarget", packagingS1_BinariesAreStampedAndBuiltForTheirTarget},
		{"S1_SharedBuildHasPlaceholdersAndNotices", packagingS1_SharedBuildHasPlaceholdersAndNotices},
		{"S1_ALeadingVIsDropped", packagingS1_ALeadingVIsDropped},
		{"S3_InstallsFromATarball", packagingS3_InstallsFromATarball},
		{"S3_RefusesATamperedTarball", packagingS3_RefusesATamperedTarball},
		{"S3_WarnsAboutMissingDependenciesAndPath", packagingS3_WarnsAboutMissingDependenciesAndPath},
		{"S3_ChecksArm64WithSysctl", packagingS3_ChecksArm64WithSysctl},
		{"S3_LinuxInstallsFromATarballAndNeedsNoSudo", packagingS3_LinuxInstallsFromATarballAndNeedsNoSudo},
		{"S3_LinuxPrintsTheInstallCommandForEachMissingDependency", packagingS3_LinuxPrintsTheInstallCommandForEachMissingDependency},
		{"S3_LinuxWarnsWhenCopilotIsASnapAndOnlyWarns", packagingS3_LinuxWarnsWhenCopilotIsASnapAndOnlyWarns},
		{"S3_LinuxWarnsWhenAppArmorStopsClaudesSandboxAndOnlyWarns", packagingS3_LinuxWarnsWhenAppArmorStopsClaudesSandboxAndOnlyWarns},
		{"S3_LinuxRefusesAnArchitectureItHasNoTarballFor", packagingS3_LinuxRefusesAnArchitectureItHasNoTarballFor},
		{"S3_LinuxTakesTheNewestReleaseThatCarriesItsTarball", packagingS3_LinuxTakesTheNewestReleaseThatCarriesItsTarball},
		{"PushTestSeamIsInTheE2EBuildAndNotInTheRelease", packagingPushTestSeamIsInTheE2EBuildAndNotInTheRelease},
		{"WindowsReleaseZips", packagingWindowsReleaseZips},
		{"WindowsReleaseForOneArchitecture", packagingWindowsReleaseForOneArchitecture},
	} {
		t.Run(c.name, c.run)
	}
}

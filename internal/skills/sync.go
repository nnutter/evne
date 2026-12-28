package skills

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nnutter/evne/internal/gitfetch"
	"github.com/nnutter/evne/internal/githubmeta"
	"github.com/nnutter/evne/internal/lockfile"
	"github.com/nnutter/evne/internal/source"
	"github.com/nnutter/evne/internal/treehash"
)

// SyncStatus describes the reconciliation outcome for a skill.
type SyncStatus string

const (
	// StatusOK indicates the skill on disk matches its expected contents.
	StatusOK SyncStatus = "ok"
	// StatusRestored indicates the skill was missing or drifted and was restored.
	StatusRestored SyncStatus = "restored"
	// StatusNeedsRestore indicates the skill would be restored if DryRun were false.
	StatusNeedsRestore SyncStatus = "needs-restore"
	// StatusUpdated indicates the skill was updated to the latest source revision.
	StatusUpdated SyncStatus = "updated"
	// StatusNeedsUpdate indicates the skill would be updated if DryRun were false.
	StatusNeedsUpdate SyncStatus = "needs-update"
	// StatusInstalled indicates a newly discovered skill from a source was installed.
	StatusInstalled SyncStatus = "installed"
	// StatusNewAvailable indicates a newly discovered skill is available under DryRun.
	StatusNewAvailable SyncStatus = "new-available"
	// StatusRemoved indicates a skill deleted upstream was removed locally.
	StatusRemoved SyncStatus = "removed"
	// StatusRemovedUpstream indicates a skill was deleted upstream and left locally.
	StatusRemovedUpstream SyncStatus = "removed-upstream"
	// StatusDelayed indicates an update is held back by the minimum-age delay.
	StatusDelayed SyncStatus = "delayed"
	// StatusSkipped indicates a skill or source was skipped because approval was not granted.
	StatusSkipped SyncStatus = "skipped"

	shortCommitLen = 7
)

// SyncOptions configures Sync behavior.
type SyncOptions struct {
	DryRun                      bool
	Update                      bool
	Discover                    bool
	AddDiscovered               []string
	SkipSources                 []string
	Filter                      FilterOptions
	MinAge                      time.Duration
	MinAgeForSource             func(source string) time.Duration
	AllowNonGitHub              bool
	AllowExtraFiles             bool
	ExtraFilesExcludedForSource func(source string) bool
	ApproveNonGitHub            func(req NonGitHubSourceRequest) (bool, error)
	ApproveExtraFiles           func(req ExtraFilesRequest) (bool, error)
	Resolver                    GitHubResolver
	Now                         func() time.Time
	SelectNewSkills             func(source string, names []string) ([]string, error)
	SelectRemovedSkills         func(source string, names []string) ([]string, error)
}

// SyncSkillResult reports the sync outcome for a single skill.
type SyncSkillResult struct {
	Name   string
	Status SyncStatus
	Reason string
}

// SyncError records a non-fatal error encountered for a source or skill during Sync.
type SyncError struct {
	Target string
	Err    error
}

// SyncReport summarizes a Sync run.
type SyncReport struct {
	Skills    []SyncSkillResult
	Untracked []string
	Errors    []SyncError
}

type restoreTarget struct {
	name   string
	entry  lockfile.Entry
	reason string
}

type fetchGroupKey struct {
	url    string
	ref    string
	commit string
}

type restoreGroupBatch struct {
	key     fetchGroupKey
	targets []restoreTarget
}

type batchUpdatePolicy struct {
	discoverNew bool
	autoAdd     bool
	autoRemove  bool
}

// Sync verifies selected skills recorded in paths.LockPath against their
// on-disk contents in paths.SkillsDir. When opts.Update is true, Sync fetches
// the latest revision from each source (excluding any matching
// opts.SkipSources), prompts to remove locked skills deleted upstream via
// opts.SelectRemovedSkills (or removes them automatically when the source
// matches opts.AddDiscovered), and when opts.Discover is true (or a source
// matches opts.AddDiscovered), discovers uninstalled skills and installs
// auto-accepted or selected ones via opts.SelectNewSkills. Directories in
// paths.SkillsDir that are not in the lock file are reported in
// SyncReport.Untracked when unscoped.
func Sync(ctx context.Context, paths Paths, opts SyncOptions) (SyncReport, error) {
	if err := validateSyncOptions(opts); err != nil {
		return SyncReport{}, err
	}

	lock, err := lockfile.Read(paths.LockPath)
	if err != nil {
		return SyncReport{}, err
	}

	selected, err := FilterLocked(lock.Skills, opts.Filter)
	if err != nil {
		return SyncReport{}, err
	}

	resultsByName := make(map[string]SyncSkillResult, len(selected))
	var syncErrors []SyncError
	if opts.Update {
		if err := syncWithUpdates(ctx, paths, &lock, selected, opts, resultsByName, &syncErrors); err != nil {
			return SyncReport{}, err
		}
	} else {
		if err := syncLocked(ctx, paths, &lock, selected, opts, resultsByName, &syncErrors); err != nil {
			return SyncReport{}, err
		}
	}

	var untracked []string
	if !opts.Filter.IsScoped() {
		untracked, err = findUntrackedDirs(paths.SkillsDir, lock.Skills)
		if err != nil {
			return SyncReport{}, err
		}
	}

	results := make([]SyncSkillResult, 0, len(resultsByName))
	for _, name := range slices.Sorted(maps.Keys(resultsByName)) {
		results = append(results, resultsByName[name])
	}
	return SyncReport{
		Skills:    results,
		Untracked: untracked,
		Errors:    syncErrors,
	}, nil
}

func syncLocked(
	ctx context.Context,
	paths Paths,
	lock *lockfile.File,
	selected map[string]lockfile.Entry,
	opts SyncOptions,
	resultsByName map[string]SyncSkillResult,
	syncErrors *[]SyncError,
) error {
	var toRestore []restoreTarget
	for _, name := range slices.Sorted(maps.Keys(selected)) {
		entry := selected[name]
		reason, err := checkSkillOnDisk(paths.SkillsDir, name, entry)
		if err != nil {
			return err
		}
		if reason == "" {
			resultsByName[name] = SyncSkillResult{Name: name, Status: StatusOK}
			continue
		}
		toRestore = append(toRestore, restoreTarget{
			name:   name,
			entry:  entry,
			reason: reason,
		})
	}
	return applyOrPlanRestores(ctx, paths, lock, toRestore, opts, resultsByName, syncErrors)
}

func syncWithUpdates(
	ctx context.Context,
	paths Paths,
	lock *lockfile.File,
	selected map[string]lockfile.Entry,
	opts SyncOptions,
	resultsByName map[string]SyncSkillResult,
	syncErrors *[]SyncError,
) error {
	targets := make([]restoreTarget, 0, len(selected))
	for _, name := range slices.Sorted(maps.Keys(selected)) {
		targets = append(targets, restoreTarget{
			name:  name,
			entry: selected[name],
		})
	}
	if len(targets) == 0 {
		return nil
	}

	batches := groupUpdateTargets(targets)
	now := clockOrDefault(opts.Now)
	lockUpdated := false
	allowDiscover := len(opts.Filter.Skills) == 0

	for _, batch := range batches {
		if batchMatchesSources(batch, opts.SkipSources) {
			continue
		}
		policy := makeBatchUpdatePolicy(allowDiscover, batch, opts)
		updated, err := updateBatch(ctx, paths.SkillsDir, lock, batch, opts, policy, now, resultsByName, syncErrors)
		if err != nil {
			return err
		}
		if updated {
			lockUpdated = true
		}
	}

	if lockUpdated {
		return lockfile.Write(paths.LockPath, *lock)
	}
	return nil
}

func validateSyncOptions(opts SyncOptions) error {
	if opts.Update {
		return nil
	}
	if opts.Discover {
		return errors.New("--discover and --add-discovered require --update")
	}
	if len(opts.AddDiscovered) > 0 {
		return errors.New("--discover and --add-discovered require --update")
	}
	if len(opts.SkipSources) > 0 {
		return errors.New("--skip-source requires --update")
	}
	if opts.MinAge > 0 {
		return errors.New("--min-age requires --update")
	}
	if opts.MinAgeForSource != nil {
		return errors.New("--min-age requires --update")
	}
	if opts.AllowNonGitHub {
		return errors.New("--allow-non-github requires --update")
	}
	if opts.AllowExtraFiles {
		return errors.New("--allow-extra-files requires --update")
	}
	if opts.ExtraFilesExcludedForSource != nil {
		return errors.New("extra-file exclusions require --update")
	}
	return nil
}

func makeBatchUpdatePolicy(allowDiscover bool, batch restoreGroupBatch, opts SyncOptions) batchUpdatePolicy {
	autoRemove := batchMatchesSources(batch, opts.AddDiscovered)
	autoAdd := false
	if allowDiscover {
		autoAdd = autoRemove
	}
	return batchUpdatePolicy{
		discoverNew: shouldDiscoverBatch(allowDiscover, opts.Discover, autoAdd),
		autoAdd:     autoAdd,
		autoRemove:  autoRemove,
	}
}

func shouldDiscoverBatch(allowDiscover, discover, autoAdd bool) bool {
	if !allowDiscover {
		return false
	}
	if discover {
		return true
	}
	return autoAdd
}

func batchMatchesSources(batch restoreGroupBatch, rawSources []string) bool {
	if len(batch.targets) == 0 {
		return false
	}
	if len(rawSources) == 0 {
		return false
	}
	entry := batch.targets[0].entry
	for _, raw := range rawSources {
		query := strings.TrimSpace(raw)
		if query == "" {
			continue
		}
		parsed, err := source.Parse(query)
		if entryMatchesSource(entry, query, parsed, err == nil) {
			return true
		}
	}
	return false
}

func groupUpdateTargets(targets []restoreTarget) []restoreGroupBatch {
	byKey := make(map[fetchGroupKey][]restoreTarget)
	for _, t := range targets {
		key := fetchGroupKey{
			url: t.entry.SourceURL,
			ref: t.entry.Ref,
		}
		byKey[key] = append(byKey[key], t)
	}
	return sortedBatches(byKey)
}

type resolvedBatch struct {
	skills []gitfetch.Skill
	res    githubmeta.Resolution
	minAge time.Duration
}

func updateBatch(
	ctx context.Context,
	skillsDir string,
	lock *lockfile.File,
	batch restoreGroupBatch,
	opts SyncOptions,
	policy batchUpdatePolicy,
	now time.Time,
	results map[string]SyncSkillResult,
	syncErrors *[]SyncError,
) (bool, error) {
	fetched, ok, err := fetchBatchSkills(ctx, batch, opts, policy.discoverNew, results, syncErrors)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}

	lockUpdated, removedTargets := applyBatchTargets(skillsDir, lock, batch.targets, fetched, opts, now, results, syncErrors)

	if len(removedTargets) > 0 {
		removedAny, err := handleRemovedSourceSkills(skillsDir, lock, batch, removedTargets, opts, policy.autoRemove, results)
		if err != nil {
			return lockUpdated, err
		}
		if removedAny {
			lockUpdated = true
		}
	}

	if policy.discoverNew {
		installedNew, err := handleNewSourceSkills(skillsDir, lock, batch, fetched.skills, opts, policy.autoAdd, now, results, syncErrors)
		if err != nil {
			return lockUpdated, err
		}
		if installedNew {
			lockUpdated = true
		}
	}
	return lockUpdated, nil
}

func fetchBatchSkills(
	ctx context.Context,
	batch restoreGroupBatch,
	opts SyncOptions,
	discoverNew bool,
	results map[string]SyncSkillResult,
	syncErrors *[]SyncError,
) (resolvedBatch, bool, error) {
	res, minAge, proceed := checkUpdateBatchPolicy(ctx, batch, opts, results, syncErrors)
	if !proceed {
		return resolvedBatch{}, false, nil
	}
	var skillPaths []string
	if !discoverNew {
		skillPaths = collectExplicitSkillPaths(batch.targets)
	}
	fetched, err := gitfetch.Fetch(ctx, gitfetch.FetchOptions{
		URL:        batch.key.url,
		Ref:        batch.key.ref,
		Commit:     res.Commit,
		SkillPaths: skillPaths,
	})
	if err != nil {
		if ctx.Err() != nil {
			return resolvedBatch{}, false, ctx.Err()
		}
		*syncErrors = append(*syncErrors, SyncError{
			Target: batchSourceLabel(batch),
			Err:    formatBatchFetchError(batch.key.url, err),
		})
		return resolvedBatch{}, false, nil
	}
	return resolvedBatch{skills: fetched, res: res, minAge: minAge}, true, nil
}

func checkUpdateBatchPolicy(
	ctx context.Context,
	batch restoreGroupBatch,
	opts SyncOptions,
	results map[string]SyncSkillResult,
	syncErrors *[]SyncError,
) (githubmeta.Resolution, time.Duration, bool) {
	if len(batch.targets) == 0 {
		return githubmeta.Resolution{}, 0, true
	}
	entry := batch.targets[0].entry
	if entry.SourceType != source.TypeGitHub {
		if !opts.AllowNonGitHub {
			return githubmeta.Resolution{}, 0, approveBatchNonGitHub(batch, entry, opts, results, syncErrors)
		}
		return githubmeta.Resolution{}, 0, true
	}

	minAge := effectiveMinAge(entry.Source, opts.MinAge, opts.MinAgeForSource)
	res, err := resolveGitHubDelay(ctx, opts.Resolver, entry.SourceType, entry.Source, batch.key.ref, minAge)
	if err != nil {
		if githubmeta.IsMinAgeBlocked(err) {
			markBatchDelayed(batch, err.Error(), results)
			return githubmeta.Resolution{}, minAge, false
		}
		*syncErrors = append(*syncErrors, SyncError{
			Target: batchSourceLabel(batch),
			Err:    err,
		})
		return githubmeta.Resolution{}, minAge, false
	}
	return res, minAge, true
}

func approveBatchNonGitHub(
	batch restoreGroupBatch,
	entry lockfile.Entry,
	opts SyncOptions,
	results map[string]SyncSkillResult,
	syncErrors *[]SyncError,
) bool {
	if opts.DryRun {
		markBatchSkipped(batch, "non-GitHub source requires approval (--allow-non-github)", results)
		return false
	}
	approved, err := approveNonGitHubSource(entry.SourceType, opts.AllowNonGitHub, opts.ApproveNonGitHub, NonGitHubSourceRequest{
		Source: batchSourceLabel(batch),
		URL:    batch.key.url,
		Action: "update",
	})
	if err != nil {
		*syncErrors = append(*syncErrors, SyncError{
			Target: batchSourceLabel(batch),
			Err:    err,
		})
		return false
	}
	if !approved {
		markBatchSkipped(batch, "non-GitHub source not approved", results)
		return false
	}
	return true
}

func markBatchSkipped(batch restoreGroupBatch, reason string, results map[string]SyncSkillResult) {
	for _, target := range batch.targets {
		results[target.name] = SyncSkillResult{
			Name:   target.name,
			Status: StatusSkipped,
			Reason: reason,
		}
	}
}

func markBatchDelayed(batch restoreGroupBatch, reason string, results map[string]SyncSkillResult) {
	for _, target := range batch.targets {
		results[target.name] = SyncSkillResult{
			Name:   target.name,
			Status: StatusDelayed,
			Reason: reason,
		}
	}
}

func applyBatchTargets(
	skillsDir string,
	lock *lockfile.File,
	targets []restoreTarget,
	rb resolvedBatch,
	opts SyncOptions,
	now time.Time,
	results map[string]SyncSkillResult,
	syncErrors *[]SyncError,
) (bool, []restoreTarget) {
	lockUpdated := false
	var removedTargets []restoreTarget
	for _, target := range targets {
		sk, ok := matchFetchedSkill(target.name, target.entry, rb.skills)
		if !ok {
			removedTargets = append(removedTargets, target)
			continue
		}
		updated, err := applyUpdateTarget(skillsDir, lock, target, sk, rb.res, rb.minAge, opts, now, results)
		if err != nil {
			*syncErrors = append(*syncErrors, SyncError{
				Target: target.name,
				Err:    err,
			})
			continue
		}
		if updated {
			lockUpdated = true
		}
	}
	return lockUpdated, removedTargets
}

func applyUpdateTarget(
	skillsDir string,
	lock *lockfile.File,
	target restoreTarget,
	sk gitfetch.Skill,
	res githubmeta.Resolution,
	minAge time.Duration,
	opts SyncOptions,
	now time.Time,
	results map[string]SyncSkillResult,
) (bool, error) {
	diskReason, err := checkSkillOnDisk(skillsDir, target.name, target.entry)
	if err != nil {
		return false, err
	}

	if sk.FolderHash != target.entry.SkillFolderHash {
		return applyHashChangedUpdate(skillsDir, lock, target, sk, res, opts, now, results)
	}

	if diskReason != "" {
		if opts.DryRun {
			results[target.name] = SyncSkillResult{
				Name:   target.name,
				Status: StatusNeedsRestore,
				Reason: diskReason,
			}
			return false, nil
		}
		return installUpdatedSkill(skillsDir, lock, target, sk, StatusRestored, diskReason, now, results)
	}

	if res.Delayed {
		results[target.name] = SyncSkillResult{
			Name:   target.name,
			Status: StatusDelayed,
			Reason: formatDelayedReason(res, minAge, now),
		}
		return false, nil
	}
	results[target.name] = SyncSkillResult{Name: target.name, Status: StatusOK}
	return false, nil
}

func applyHashChangedUpdate(
	skillsDir string,
	lock *lockfile.File,
	target restoreTarget,
	sk gitfetch.Skill,
	res githubmeta.Resolution,
	opts SyncOptions,
	now time.Time,
	results map[string]SyncSkillResult,
) (bool, error) {
	existing, err := readDiskSkillFiles(filepath.Join(skillsDir, target.name))
	if err != nil {
		return false, err
	}
	changes := DiffExtraFiles(existing, sk.Files)
	reason := formatUpdateReasonWithDelay(target.entry.Commit, sk.Commit, res)
	sourceLabel := cmp.Or(target.entry.Source, target.entry.SourceURL)
	allowExtraFiles := extraFilesAllowedForSource(sourceLabel, opts.AllowExtraFiles, opts.ExtraFilesExcludedForSource)

	if opts.DryRun {
		if needsExtraFileApproval(changes, allowExtraFiles) {
			reason = fmt.Sprintf("%s; requires approval: %d non-SKILL.md change(s)", reason, len(changes))
		}
		results[target.name] = SyncSkillResult{
			Name:   target.name,
			Status: StatusNeedsUpdate,
			Reason: reason,
		}
		return false, nil
	}

	approved, err := checkExtraFilesApproval(target.name, sourceLabel, "update", changes, allowExtraFiles, opts.ApproveExtraFiles)
	if err != nil {
		return false, err
	}
	if !approved {
		results[target.name] = SyncSkillResult{
			Name:   target.name,
			Status: StatusSkipped,
			Reason: "extra file changes not approved",
		}
		return false, nil
	}
	return installUpdatedSkill(skillsDir, lock, target, sk, StatusUpdated, reason, now, results)
}

func needsExtraFileApproval(changes []ExtraFileChange, allow bool) bool {
	if allow {
		return false
	}
	return len(changes) > 0
}

func formatUpdateReasonWithDelay(oldCommit, newCommit string, res githubmeta.Resolution) string {
	reason := formatUpdateReason(oldCommit, newCommit)
	if !res.Delayed {
		return reason
	}
	if res.LatestCommit == "" {
		return reason
	}
	return reason + "; latest " + shortCommit(res.LatestCommit) + " delayed"
}

func installUpdatedSkill(
	skillsDir string,
	lock *lockfile.File,
	target restoreTarget,
	sk gitfetch.Skill,
	status SyncStatus,
	reason string,
	now time.Time,
	results map[string]SyncSkillResult,
) (bool, error) {
	sk.Name = target.name
	if _, err := installSkill(skillsDir, sk); err != nil {
		return false, fmt.Errorf("update skill %q: %w", target.name, err)
	}
	entry := target.entry
	entry.SkillFolderHash = sk.FolderHash
	entry.Commit = sk.Commit
	if entry.SkillPath == "" {
		entry.SkillPath = sk.SkillPath
	}
	lockfile.Upsert(lock, target.name, entry, now)
	results[target.name] = SyncSkillResult{
		Name:   target.name,
		Status: status,
		Reason: reason,
	}
	return true, nil
}

func handleRemovedSourceSkills(
	skillsDir string,
	lock *lockfile.File,
	batch restoreGroupBatch,
	removedTargets []restoreTarget,
	opts SyncOptions,
	autoRemove bool,
	results map[string]SyncSkillResult,
) (bool, error) {
	sourceLabel := batchSourceLabel(batch)
	if opts.DryRun {
		for _, target := range removedTargets {
			results[target.name] = SyncSkillResult{
				Name:   target.name,
				Status: StatusRemovedUpstream,
				Reason: sourceLabel,
			}
		}
		return false, nil
	}

	chosen, err := chooseRemovedSkills(sourceLabel, removedTargets, autoRemove, opts.SelectRemovedSkills)
	if err != nil {
		return false, err
	}

	lockUpdated := false
	for _, target := range removedTargets {
		if !slices.Contains(chosen, target.name) {
			results[target.name] = SyncSkillResult{
				Name:   target.name,
				Status: StatusRemovedUpstream,
				Reason: sourceLabel,
			}
			continue
		}
		if err := validateSkillName(target.name); err != nil {
			return lockUpdated, err
		}
		deletedFromLock, err := removeOne(target.name, skillsDir, lock)
		if err != nil {
			return lockUpdated, fmt.Errorf("remove skill %q: %w", target.name, err)
		}
		if deletedFromLock {
			lockUpdated = true
		}
		results[target.name] = SyncSkillResult{
			Name:   target.name,
			Status: StatusRemoved,
			Reason: sourceLabel,
		}
	}
	return lockUpdated, nil
}

func chooseRemovedSkills(
	sourceLabel string,
	removedTargets []restoreTarget,
	autoRemove bool,
	selectFn func(source string, names []string) ([]string, error),
) ([]string, error) {
	names := make([]string, 0, len(removedTargets))
	for _, target := range removedTargets {
		names = append(names, target.name)
	}
	if autoRemove {
		return names, nil
	}
	if selectFn == nil {
		return nil, nil
	}
	return selectFn(sourceLabel, names)
}

func handleNewSourceSkills(
	skillsDir string,
	lock *lockfile.File,
	batch restoreGroupBatch,
	fetched []gitfetch.Skill,
	opts SyncOptions,
	autoAdd bool,
	now time.Time,
	results map[string]SyncSkillResult,
	syncErrors *[]SyncError,
) (bool, error) {
	candidates := newSkillsForSource(lock.Skills, batch.key.url, fetched)
	if len(candidates) == 0 {
		return false, nil
	}

	template := batch.targets[0].entry
	sourceLabel := cmp.Or(template.Source, template.SourceURL)
	allowExtraFiles := extraFilesAllowedForSource(sourceLabel, opts.AllowExtraFiles, opts.ExtraFilesExcludedForSource)

	if opts.DryRun {
		recordDryRunNewSkills(sourceLabel, candidates, allowExtraFiles, results)
		return false, nil
	}

	chosen, err := chooseNewSkills(sourceLabel, candidates, autoAdd, opts.SelectNewSkills)
	if err != nil {
		return false, err
	}

	lockUpdated := false
	for _, sk := range chosen {
		approved, approveErr := checkExtraFilesApproval(sk.Name, sourceLabel, "install", ExtraFiles(sk.Files), allowExtraFiles, opts.ApproveExtraFiles)
		if approveErr != nil {
			*syncErrors = append(*syncErrors, SyncError{Target: sk.Name, Err: approveErr})
			continue
		}
		if !approved {
			results[sk.Name] = SyncSkillResult{Name: sk.Name, Status: StatusSkipped, Reason: "extra files not approved"}
			continue
		}
		if _, err := installSkill(skillsDir, sk); err != nil {
			return lockUpdated, fmt.Errorf("install new skill %q: %w", sk.Name, err)
		}
		lockfile.Upsert(lock, sk.Name, lockfile.Entry{
			Source:          template.Source,
			SourceType:      template.SourceType,
			SourceURL:       template.SourceURL,
			Ref:             template.Ref,
			Commit:          sk.Commit,
			SkillPath:       sk.SkillPath,
			SkillFolderHash: sk.FolderHash,
		}, now)
		results[sk.Name] = SyncSkillResult{
			Name:   sk.Name,
			Status: StatusInstalled,
			Reason: sourceLabel,
		}
		lockUpdated = true
	}
	return lockUpdated, nil
}

func recordDryRunNewSkills(sourceLabel string, candidates []gitfetch.Skill, allowExtraFiles bool, results map[string]SyncSkillResult) {
	for _, sk := range candidates {
		reason := sourceLabel
		changes := ExtraFiles(sk.Files)
		if needsExtraFileApproval(changes, allowExtraFiles) {
			reason = fmt.Sprintf("%s; requires approval: %d extra file(s)", sourceLabel, len(changes))
		}
		results[sk.Name] = SyncSkillResult{
			Name:   sk.Name,
			Status: StatusNewAvailable,
			Reason: reason,
		}
	}
}

func newSkillsForSource(locked map[string]lockfile.Entry, sourceURL string, fetched []gitfetch.Skill) []gitfetch.Skill {
	var candidates []gitfetch.Skill
	for _, sk := range fetched {
		if !isSkillLockedForSource(locked, sourceURL, sk) {
			candidates = append(candidates, sk)
		}
	}
	return candidates
}

func chooseNewSkills(
	sourceLabel string,
	candidates []gitfetch.Skill,
	autoAdd bool,
	selectFn func(source string, names []string) ([]string, error),
) ([]gitfetch.Skill, error) {
	if autoAdd {
		return candidates, nil
	}
	if selectFn == nil {
		return nil, nil
	}

	names := make([]string, 0, len(candidates))
	for _, sk := range candidates {
		names = append(names, sk.Name)
	}
	selectedNames, err := selectFn(sourceLabel, names)
	if err != nil {
		return nil, err
	}
	if len(selectedNames) == 0 {
		return nil, nil
	}

	var chosen []gitfetch.Skill
	for _, sk := range candidates {
		if slices.Contains(selectedNames, sk.Name) {
			chosen = append(chosen, sk)
		}
	}
	return chosen, nil
}

func isSkillLockedForSource(locked map[string]lockfile.Entry, sourceURL string, sk gitfetch.Skill) bool {
	if _, ok := locked[sk.Name]; ok {
		return true
	}
	for _, entry := range locked {
		if entry.SourceURL != sourceURL {
			continue
		}
		if entry.SkillPath == "" {
			continue
		}
		if entry.SkillPath == sk.SkillPath {
			return true
		}
	}
	return false
}

func formatUpdateReason(oldCommit, newCommit string) string {
	oldShort := shortCommit(oldCommit)
	newShort := shortCommit(newCommit)
	if oldShort == "" {
		return "updated"
	}
	if newShort == "" {
		return "updated"
	}
	return oldShort + " -> " + newShort
}

func shortCommit(commit string) string {
	if len(commit) <= shortCommitLen {
		return commit
	}
	return commit[:shortCommitLen]
}

func applyOrPlanRestores(
	ctx context.Context,
	paths Paths,
	lock *lockfile.File,
	toRestore []restoreTarget,
	opts SyncOptions,
	resultsByName map[string]SyncSkillResult,
	syncErrors *[]SyncError,
) error {
	if opts.DryRun {
		for _, target := range toRestore {
			resultsByName[target.name] = SyncSkillResult{
				Name:   target.name,
				Status: StatusNeedsRestore,
				Reason: target.reason,
			}
		}
		return nil
	}

	lockUpdated, err := restoreTargets(ctx, paths.SkillsDir, lock, toRestore, resultsByName, syncErrors)
	if err != nil {
		return err
	}
	if lockUpdated {
		return lockfile.Write(paths.LockPath, *lock)
	}
	return nil
}

func checkSkillOnDisk(skillsDir, name string, entry lockfile.Entry) (string, error) {
	if err := validateSkillName(name); err != nil {
		return "", err
	}
	dir := filepath.Join(skillsDir, name)
	info, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "missing", nil
		}
		return "", fmt.Errorf("stat skill directory %q: %w", dir, err)
	}
	if !info.IsDir() {
		return "not a directory", nil
	}
	if entry.SkillFolderHash == "" {
		return "unhashed", nil
	}
	diskHash, err := treehash.HashDir(dir)
	if err != nil {
		return "", fmt.Errorf("hash skill directory %q: %w", dir, err)
	}
	if diskHash != entry.SkillFolderHash {
		return "drifted", nil
	}
	return "", nil
}

func restoreTargets(
	ctx context.Context,
	skillsDir string,
	lock *lockfile.File,
	targets []restoreTarget,
	results map[string]SyncSkillResult,
	syncErrors *[]SyncError,
) (bool, error) {
	if len(targets) == 0 {
		return false, nil
	}

	groups := groupRestoreTargets(targets)
	now := time.Now().UTC()
	lockUpdated := false

	for _, group := range groups {
		updated, err := restoreGroup(ctx, skillsDir, lock, group, now, results, syncErrors)
		if err != nil {
			return lockUpdated, err
		}
		if updated {
			lockUpdated = true
		}
	}
	return lockUpdated, nil
}

func groupRestoreTargets(targets []restoreTarget) []restoreGroupBatch {
	byKey := make(map[fetchGroupKey][]restoreTarget)
	for _, t := range targets {
		key := fetchGroupKey{
			url:    t.entry.SourceURL,
			ref:    t.entry.Ref,
			commit: t.entry.Commit,
		}
		byKey[key] = append(byKey[key], t)
	}
	return sortedBatches(byKey)
}

func sortedBatches(byKey map[fetchGroupKey][]restoreTarget) []restoreGroupBatch {
	batches := make([]restoreGroupBatch, 0, len(byKey))
	for k, groupTargets := range byKey {
		batches = append(batches, restoreGroupBatch{key: k, targets: groupTargets})
	}
	slices.SortFunc(batches, func(a, b restoreGroupBatch) int {
		if c := cmp.Compare(a.key.url, b.key.url); c != 0 {
			return c
		}
		if c := cmp.Compare(a.key.ref, b.key.ref); c != 0 {
			return c
		}
		return cmp.Compare(a.key.commit, b.key.commit)
	})
	return batches
}

func restoreGroup(
	ctx context.Context,
	skillsDir string,
	lock *lockfile.File,
	batch restoreGroupBatch,
	now time.Time,
	results map[string]SyncSkillResult,
	syncErrors *[]SyncError,
) (bool, error) {
	skillPaths := collectExplicitSkillPaths(batch.targets)
	fetched, err := gitfetch.Fetch(ctx, gitfetch.FetchOptions{
		URL:        batch.key.url,
		Ref:        batch.key.ref,
		Commit:     batch.key.commit,
		SkillPaths: skillPaths,
	})
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		*syncErrors = append(*syncErrors, SyncError{
			Target: batchSourceLabel(batch),
			Err:    formatBatchFetchError(batch.key.url, err),
		})
		return false, nil
	}

	lockUpdated := false
	for _, target := range batch.targets {
		sk, ok := matchFetchedSkill(target.name, target.entry, fetched)
		if !ok {
			*syncErrors = append(*syncErrors, SyncError{
				Target: target.name,
				Err:    fmt.Errorf("skill %q not found in %q", target.name, batch.key.url),
			})
			continue
		}
		sk.Name = target.name
		if _, err := installSkill(skillsDir, sk); err != nil {
			*syncErrors = append(*syncErrors, SyncError{
				Target: target.name,
				Err:    fmt.Errorf("restore skill %q: %w", target.name, err),
			})
			continue
		}
		if shouldUpdateLockEntry(target.entry, sk) {
			entry := target.entry
			entry.SkillFolderHash = sk.FolderHash
			entry.Commit = sk.Commit
			if entry.SkillPath == "" {
				entry.SkillPath = sk.SkillPath
			}
			lockfile.Upsert(lock, target.name, entry, now)
			lockUpdated = true
		}
		results[target.name] = SyncSkillResult{
			Name:   target.name,
			Status: StatusRestored,
			Reason: target.reason,
		}
	}
	return lockUpdated, nil
}

func batchSourceLabel(batch restoreGroupBatch) string {
	if len(batch.targets) > 0 {
		return cmp.Or(batch.targets[0].entry.Source, batch.key.url)
	}
	return batch.key.url
}

func formatBatchFetchError(sourceURL string, err error) error {
	if errors.Is(err, gitfetch.ErrUnauthorized) || errors.Is(err, gitfetch.ErrForbidden) {
		return err
	}
	return fmt.Errorf("fetch skills from %q: %w", sourceURL, err)
}

func collectExplicitSkillPaths(targets []restoreTarget) []string {
	var paths []string
	for _, t := range targets {
		if t.entry.SkillPath == "" {
			return nil
		}
		paths = append(paths, t.entry.SkillPath)
	}
	return paths
}

func matchFetchedSkill(name string, entry lockfile.Entry, fetched []gitfetch.Skill) (gitfetch.Skill, bool) {
	if entry.SkillPath != "" {
		for _, sk := range fetched {
			if sk.SkillPath == entry.SkillPath {
				return sk, true
			}
		}
	}
	wantName := cmp.Or(entry.SkillName, name)
	for _, sk := range fetched {
		if sk.Name == wantName {
			return sk, true
		}
	}
	return gitfetch.Skill{}, false
}

func shouldUpdateLockEntry(entry lockfile.Entry, sk gitfetch.Skill) bool {
	if entry.SkillFolderHash != sk.FolderHash {
		return true
	}
	return entry.Commit != sk.Commit
}

func findUntrackedDirs(skillsDir string, locked map[string]lockfile.Entry) ([]string, error) {
	entries, err := os.ReadDir(skillsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read skills directory %q: %w", skillsDir, err)
	}

	var untracked []string
	for _, de := range entries {
		name := de.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if _, ok := locked[name]; !ok {
			untracked = append(untracked, name)
		}
	}
	slices.Sort(untracked)
	return untracked, nil
}

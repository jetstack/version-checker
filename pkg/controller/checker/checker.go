package checker

import (
	"context"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/jetstack/version-checker/pkg/api"
	"github.com/jetstack/version-checker/pkg/controller/search"
	"github.com/jetstack/version-checker/pkg/version/semver"
	"github.com/sirupsen/logrus"
)

type Checker struct {
	search search.Searcher
}

type Result struct {
	CurrentVersion string
	LatestVersion  string
	ImageURL       string
	IsLatest       bool
	// Timestamp is the creation time of the currently running image, if it
	// could be found upstream. Zero if the image was not found.
	Timestamp time.Time
	// Available indicates whether the running image was found upstream. Nil
	// means availability could not be determined (a lookup error occurred).
	Available *bool
}

func New(search search.Searcher) *Checker {
	return &Checker{
		search: search,
	}
}

// Container will return the result of the given container's current version, compared to the latest upstream.
func (c *Checker) Container(ctx context.Context, log *logrus.Entry,
	pod *corev1.Pod,
	container *corev1.Container,
	opts *api.Options,
) (*Result, error) {
	statusSHA := containerStatusImageSHA(pod, container.Name)
	if len(statusSHA) == 0 {
		return nil, nil
	}

	imageURL, currentTag, currentSHA := urlTagSHAFromImage(container.Image)
	usingSHA, usingTag := len(currentSHA) > 0, len(currentTag) > 0

	if opts.ResolveSHAToTags {

		if len(*opts.OverrideURL) > 0 {
			imageURL = *opts.OverrideURL
		}
		resolvedTag, err := c.search.ResolveSHAToTag(ctx, imageURL, currentSHA)

		if len(resolvedTag) > 0 && err == nil {
			log.Infof("Successfully resolved tag for sha256: %s at url: %s", currentSHA, imageURL)
			currentTag = resolvedTag
			usingSHA = false
			usingTag = true
		}
	}

	// If using latest or no tag, then compare on SHA
	if c.isLatestOrEmptyTag(currentTag) {
		c.handleLatestOrEmptyTag(log, currentTag, currentSHA, opts)
		usingTag = false
	}

	imageURL = c.overrideImageURL(log, imageURL, opts)

	var result *Result
	var err error
	if opts.UseSHA {
		result, err = c.handleSHA(ctx, imageURL, statusSHA, opts, usingTag, currentTag)
	} else {
		result, err = c.handleSemver(ctx, imageURL, statusSHA, currentTag, usingSHA, opts)
	}
	if err != nil {
		return nil, err
	}

	// Enrich the result with the creation timestamp and availability of the
	// currently running image. This is best-effort: a lookup error must not
	// discard the primary version-check result (availability stays unknown),
	// while a nil image with no error means the running image was not found
	// upstream (unavailable), leaving Timestamp as zero.
	currentImage, err := c.search.CurrentImage(ctx, imageURL, statusSHA, currentTag)
	if err != nil {
		log.WithField("module", "checker").Warnf("failed to look up current image: %s", err)
	} else {
		available := currentImage != nil
		result.Available = &available
		if currentImage != nil {
			result.Timestamp = currentImage.Timestamp
		}
	}

	return result, nil
}

func (c *Checker) handleLatestOrEmptyTag(log *logrus.Entry, currentTag, currentSHA string, opts *api.Options) {
	opts.UseSHA = true
	log.WithField("module", "checker").Debugf("image using %q tag, comparing image SHA %q", currentTag, currentSHA)
}

func (c *Checker) overrideImageURL(log *logrus.Entry, imageURL string, opts *api.Options) string {
	if opts.OverrideURL != nil && *opts.OverrideURL != imageURL {
		log.Debugf("overriding image URL %s -> %s", imageURL, *opts.OverrideURL)
		return *opts.OverrideURL
	}
	return imageURL
}

func (c *Checker) handleSHA(ctx context.Context, imageURL, statusSHA string, opts *api.Options, usingTag bool, currentTag string) (*Result, error) {
	result, err := c.isLatestSHA(ctx, imageURL, statusSHA, opts)
	if err != nil {
		return nil, err
	}

	if usingTag {
		result.CurrentVersion = fmt.Sprintf("%s@%s", currentTag, result.CurrentVersion)
	}

	return result, nil
}

func (c *Checker) handleSemver(ctx context.Context, imageURL, statusSHA, currentTag string, usingSHA bool, opts *api.Options) (*Result, error) {
	currentImage := semver.Parse(currentTag)
	latestImage, isLatest, err := c.isLatestSemver(ctx, imageURL, statusSHA, currentImage, opts)
	if err != nil {
		return nil, err
	}

	latestVersion := latestImage.Tag
	if usingSHA && !strings.Contains(latestVersion, "@") && latestImage.SHA != "" {
		latestVersion = fmt.Sprintf("%s@%s", latestVersion, latestImage.SHA)
	}

	if strings.Contains(latestVersion, "@") {
		currentTag = fmt.Sprintf("%s@%s", currentTag, statusSHA)
	}

	return &Result{
		CurrentVersion: currentTag,
		LatestVersion:  latestVersion,
		IsLatest:       isLatest,
		ImageURL:       imageURL,
	}, nil
}

// isLatestOrEmptyTag will return true if the given tag is "" or "latest".
func (c *Checker) isLatestOrEmptyTag(tag string) bool {
	return tag == "" || tag == "latest"
}

// isLatestSemver will return the latest image, and whether the given image is the latest.
func (c *Checker) isLatestSemver(ctx context.Context, imageURL, currentSHA string, currentImage *semver.SemVer, opts *api.Options) (*api.ImageTag, bool, error) {
	latestImage, err := c.search.LatestImage(ctx, imageURL, opts)
	if err != nil {
		return nil, false, err
	}

	// Copy before adding a digest, so the cached entry behind latestImage is
	// never modified. Children and its elements are still shared with the
	// cache and must stay read-only in this function.
	result := *latestImage

	latestImageV := semver.Parse(result.Tag)

	var isLatest bool

	// If current image not less than latest, is latest
	if !currentImage.LessThan(latestImageV) {
		isLatest = true
	}

	// If using the same image version,
	// but the SHA has been updated upstream,
	// mark not latest
	if currentImage.Equal(latestImageV) &&
		!result.MatchesSHA(currentSHA) {
		isLatest = false
		if result.SHA != "" {
			// Add the SHA as a prefix to identify that it has been updated!
			result.Tag = fmt.Sprintf("%s@%s", result.Tag, result.SHA)
		} else {
			for _, child := range result.Children {
				// Take first child's SHA for latest image tag
				if child.SHA != currentSHA {
					result.Tag = fmt.Sprintf("%s@%s", result.Tag, child.SHA)
					break
				}
			}
		}
	}

	return &result, isLatest, nil
}

// isLatestSHA will return the the result of whether the given image is the latest, according to image SHA.
func (c *Checker) isLatestSHA(ctx context.Context, imageURL, currentSHA string, opts *api.Options) (*Result, error) {
	latestImage, err := c.search.LatestImage(ctx, imageURL, opts)
	if err != nil {
		return nil, err
	}

	var (
		isLatest      bool
		latestVersion string
	)

	if latestImage.SHA != "" {
		isLatest = latestImage.SHA == currentSHA
		latestVersion = latestImage.SHA
	}

	for _, child := range latestImage.Children {
		if child.SHA == currentSHA {
			isLatest = true
			latestVersion = child.SHA
			break
		}
	}

	if len(latestImage.Tag) > 0 && latestVersion != "" {
		latestVersion = fmt.Sprintf("%s@%s", latestImage.Tag, latestVersion)
	}

	return &Result{
		CurrentVersion: currentSHA,
		LatestVersion:  latestVersion,
		IsLatest:       isLatest,
		ImageURL:       imageURL,
	}, nil
}

func (c *Checker) Search() search.Searcher {
	return c.search
}

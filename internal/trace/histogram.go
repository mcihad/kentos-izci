package trace

import (
	"math"
	"time"
)

// Durations are counted in buckets that grow by 20 percent, so that any
// percentile can be computed for any range of hours, environments and
// customers from the stored sums. Bucket 0 holds up to 1 ms, bucket i up to
// 1 ms * 1.2^i, and the last one everything longer (about 11 minutes). A
// percentile read from them is at most 20 percent off.
const (
	// Buckets is the number of buckets of trace_hourly.buckets.
	Buckets      = 75
	bucketGrowth = 1.2
)

// BucketOf returns the bucket that counts a duration.
func BucketOf(d time.Duration) int {
	ms := float64(d) / float64(time.Millisecond)
	if ms <= 1 {
		return 0
	}
	return min(int(math.Ceil(math.Log(ms)/math.Log(bucketGrowth)-1e-9)), Buckets-1)
}

// bucketBound is the longest duration of a bucket, in milliseconds.
func bucketBound(i int) float64 { return math.Pow(bucketGrowth, float64(i)) }

// Quantile estimates the duration below which the share q of the counted
// requests lie, interpolating inside its bucket. longest caps the answer; it
// is the only thing known about the last bucket. It returns 0 without
// requests.
func Quantile(buckets []int64, q float64, longest time.Duration) time.Duration {
	var total int64
	for _, n := range buckets {
		total += n
	}
	if total == 0 {
		return 0
	}
	rank := q * float64(total)
	var seen float64
	for i, n := range buckets {
		if n == 0 {
			continue
		}
		if seen+float64(n) < rank {
			seen += float64(n)
			continue
		}
		if i >= Buckets-1 {
			return longest
		}
		low := 0.0
		if i > 0 {
			low = bucketBound(i - 1)
		}
		ms := low + (bucketBound(i)-low)*(rank-seen)/float64(n)
		return min(time.Duration(ms*float64(time.Millisecond)), longest)
	}
	return longest
}

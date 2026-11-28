package domain

// ErrorShare is how much of a stretch has to fail before its tick turns red. Without it, a long
// session squeezed into a few ticks turns red whenever one error lands in each bucket.
const ErrorShare = 0.2

// tieOrder decides between kinds that appear equally often in a bucket: the rarer, more telling
// kind wins.
var tieOrder = []Kind{KindEdit, KindYou, KindClaude, KindTool}

// Downsample squeezes a session's kinds into at most max ticks. Each tick shows the most common
// kind in its stretch, or an error when errors are at least ErrorShare of it.
func Downsample(kinds []Kind, max int) []Kind {
	if max <= 0 {
		return nil
	}
	if len(kinds) <= max {
		return kinds
	}
	out := make([]Kind, max)
	size := float64(len(kinds)) / float64(max)
	for i := range out {
		from, to := int(float64(i)*size), int(float64(i+1)*size)
		if to <= from {
			to = from + 1
		}
		out[i] = dominant(kinds[from:to])
	}
	return out
}

func dominant(bucket []Kind) Kind {
	counts := map[Kind]int{}
	for _, k := range bucket {
		counts[k]++
	}
	if float64(counts[KindError]) >= ErrorShare*float64(len(bucket)) && counts[KindError] > 0 {
		return KindError
	}
	best, bestN := bucket[0], -1
	for _, k := range tieOrder {
		if counts[k] > bestN {
			best, bestN = k, counts[k]
		}
	}
	if bestN == 0 {
		return KindError
	}
	return best
}

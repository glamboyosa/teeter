package check

// settle turns the working list, where a split piece is followed by its parts,
// into the list people see. Parts replace their parent only when one of them
// is loose or has no answer. Otherwise the parent stays whole, because splitting it told the
// reader nothing new.
func settle(report Report) Report {
	settled := make([]Piece, 0, len(report.Pieces))
	for i := 0; i < len(report.Pieces); {
		end := i + 1
		for end < len(report.Pieces) && report.Pieces[end].depth > report.Pieces[i].depth {
			end++
		}
		settled = append(settled, settleFamily(report.Pieces[i:end])...)
		i = end
	}
	report.Pieces = settled
	return report
}

func settleFamily(family []Piece) []Piece {
	parent := family[0]
	if !parent.split {
		return []Piece{parent}
	}
	var parts []Piece
	for i := 1; i < len(family); {
		end := i + 1
		for end < len(family) && family[end].depth > family[i].depth {
			end++
		}
		parts = append(parts, settleFamily(family[i:end])...)
		i = end
	}

	tellsMore := false
	for _, part := range parts {
		tellsMore = tellsMore || part.Verdict == Loose || part.Verdict == Untried || part.Verdict == Unclear
	}
	if !tellsMore {
		for _, part := range parts {
			if part.Verdict == Held {
				parent.Verdict = Held
				parent.HeldBy = union(parent.HeldBy, part.HeldBy)
			}
		}
		return []Piece{parent}
	}
	return mergeNeighbours(parent, parts)
}

// mergeNeighbours joins parts that sit next to each other and share a verdict
// other than loose, so the loose ones stand out.
func mergeNeighbours(parent Piece, parts []Piece) []Piece {
	merged := []Piece{parts[0]}
	for _, part := range parts[1:] {
		last := &merged[len(merged)-1]
		if part.Verdict == Loose || part.Verdict != last.Verdict {
			merged = append(merged, part)
			continue
		}
		start, end := last.Line-parent.Line, part.Line-parent.Line+len(part.Added)
		last.Added, last.After = parent.Added[start:end], part.After
		last.HeldBy = union(last.HeldBy, part.HeldBy)
		last.sign()
	}
	return merged
}

func union(a, b []string) []string {
	joined := append([]string{}, a...)
	seen := map[string]bool{}
	for _, name := range a {
		seen[name] = true
	}
	for _, name := range b {
		if !seen[name] {
			seen[name] = true
			joined = append(joined, name)
		}
	}
	return joined
}

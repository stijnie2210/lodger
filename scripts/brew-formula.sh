#!/bin/sh
set -eu

version=${1:?usage: brew-formula.sh vX.Y.Z}
repo=stijnie2210/lodger
sums=$(gh release download "$version" -R "$repo" -p SHA256SUMS -O -)
sum() { printf '%s\n' "$sums" | awk -v f="lodger-$version-$1.tar.gz" '$2 == f { print $1 }'; }
url() { echo "https://github.com/$repo/releases/download/$version/lodger-$version-$1.tar.gz"; }

for p in darwin-arm64 darwin-amd64 linux-arm64 linux-amd64; do
  [ -n "$(sum "$p")" ] || { echo "no checksum for $p in $version" >&2; exit 1; }
done

cat <<RUBY
class Lodger < Formula
  desc "Web UI for people who rent a slice of someone else's cloud"
  homepage "https://github.com/$repo"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "$(url darwin-arm64)"
      sha256 "$(sum darwin-arm64)"
    end
    on_intel do
      url "$(url darwin-amd64)"
      sha256 "$(sum darwin-amd64)"
    end
  end

  on_linux do
    on_arm do
      url "$(url linux-arm64)"
      sha256 "$(sum linux-arm64)"
    end
    on_intel do
      url "$(url linux-amd64)"
      sha256 "$(sum linux-amd64)"
    end
  end

  def install
    bin.install "lodger"
  end

  test do
    assert_match "lodger $version", shell_output("#{bin}/lodger -version")
  end
end
RUBY

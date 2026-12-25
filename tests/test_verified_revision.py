"""Release verification may only reuse a green run for the tagged source."""
import unittest
from unittest.mock import patch

from verified_revision import verified

HEAD = "a" * 40
BASE = "b" * 40
GREEN = dict(head_sha=HEAD, conclusion="success")
PR = dict(event="pull_request", pull_requests=[dict(head={"sha": HEAD}, base={"sha": BASE})], **GREEN)


class VerifiedRevision(unittest.TestCase):
    def test_main_push(self):
        push = dict(event="push", head_branch="main", **GREEN)
        self.assertTrue(verified(push, HEAD))
        self.assertFalse(verified(push, BASE))
        self.assertFalse(verified(dict(push, head_branch="v0.4.0"), HEAD))
        self.assertFalse(verified(dict(push, event="schedule"), HEAD))

    @patch("verified_revision.subprocess.run")
    def test_pr_merge_tree_must_match(self, git):
        git.return_value.returncode = 0
        self.assertTrue(verified(PR, HEAD))
        git.assert_called_once_with(["git", "merge-base", "--is-ancestor", BASE, HEAD])
        git.return_value.returncode = 1
        self.assertFalse(verified(PR, HEAD))

    @patch("verified_revision.subprocess.run")
    def test_uncertain_results_force_full_verification(self, git):
        for result in ("failure", "cancelled", "skipped", None):
            self.assertFalse(verified(dict(PR, conclusion=result), HEAD))
        self.assertFalse(verified(PR, BASE))
        self.assertFalse(verified(dict(PR, pull_requests=[]), HEAD))
        self.assertFalse(verified(dict(PR, pull_requests=[{"head": {"sha": HEAD}}]), HEAD))
        git.assert_not_called()


if __name__ == "__main__":
    unittest.main()

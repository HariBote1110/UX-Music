import Foundation
import Testing
@testable import UX_Music

struct VisualiserAnimatorTests {
    private let start: TimeInterval = 100
    private let rise = VisualiserAnimator.riseDuration
    private let fall = VisualiserAnimator.fallDuration

    @Test func startsWithSixBarsAtRestAndSettled() {
        let animator = VisualiserAnimator()
        #expect(animator.bars.count == 6)
        #expect(animator.levels(at: start) == [0, 0, 0, 0, 0, 0])
        #expect(animator.isSettled(at: start))
    }

    @Test func aRiseReachesTheMidpointHalfwayAndTheTargetAtTheRiseDuration() {
        var animator = VisualiserAnimator()
        animator.setTargets([1, 0, 0, 0, 0, 0], at: start)
        #expect(abs(animator.level(of: 0, at: start + rise / 2) - 0.5) < 1e-9)
        #expect(animator.level(of: 0, at: start + rise) == 1)
        #expect(!animator.isSettled(at: start + rise / 2))
        #expect(animator.isSettled(at: start + rise))
    }

    @Test func aFallTakesTheFallDuration() {
        var animator = VisualiserAnimator()
        animator.setTargets([1, 1, 1, 1, 1, 1], at: start)
        let fallStart = start + rise
        animator.setTargets([0, 0, 0, 0, 0, 0], at: fallStart)
        #expect(abs(animator.level(of: 0, at: fallStart + fall / 2) - 0.5) < 1e-9)
        #expect(animator.level(of: 0, at: fallStart + fall) == 0)
        #expect(!animator.isSettled(at: fallStart + fall * 0.99))
        #expect(animator.isSettled(at: fallStart + fall))
    }

    @Test func mixedTargetsGiveEachBarItsOwnDuration() {
        var animator = VisualiserAnimator()
        animator.setTargets([1, 1, 1, 1, 1, 1], at: start)
        let fallStart = start + rise
        animator.setTargets([0.5, 1, 0, 1, 1, 1], at: fallStart)
        #expect(animator.bars[0].duration == fall)
        #expect(animator.bars[1].duration == 0)
        #expect(animator.bars[2].duration == fall)
        #expect(animator.bars[3].duration == 0)
    }

    @Test func barsAtTheirTargetAlreadySettleAtOnce() {
        var animator = VisualiserAnimator()
        animator.setTargets([0.5, 0, 0.5, 0, 0.5, 0], at: start)
        #expect(animator.bars[1].duration == 0)
        #expect(animator.isSettled(at: start + rise))
        #expect(!animator.isSettled(at: start))
    }

    @Test func aRetargetMidMoveIsContinuousAndTheNewDirectionDecidesTheDuration() {
        var animator = VisualiserAnimator()
        animator.setTargets([1, 0, 0, 0, 0, 0], at: start)
        let middle = start + rise / 2
        let before = animator.level(of: 0, at: middle)
        animator.setTargets([0, 0, 0, 0, 0, 0], at: middle)
        #expect(abs(animator.level(of: 0, at: middle) - before) < 1e-12)
        #expect(animator.bars[0].duration == fall)
        #expect(abs(animator.level(of: 0, at: middle + fall / 2) - before / 2) < 1e-9)
        #expect(animator.level(of: 0, at: middle + fall) == 0)

        // Retarget upwards while falling: the rise duration applies from the displayed level.
        let quarter = middle + fall / 4
        let displayed = animator.level(of: 0, at: quarter)
        animator.setTargets([1, 0, 0, 0, 0, 0], at: quarter)
        #expect(abs(animator.level(of: 0, at: quarter) - displayed) < 1e-12)
        #expect(animator.bars[0].duration == rise)
        #expect(animator.level(of: 0, at: quarter + rise) == 1)
    }

    @Test func aRiseAndAFallNeverLeaveTheirRangeOrReverse() {
        var animator = VisualiserAnimator()
        animator.setTargets([1, 1, 1, 1, 1, 1], at: start)
        var previous = animator.level(of: 0, at: start)
        for step in 0...80 {
            let value = animator.level(of: 0, at: start + Double(step) / 1000)
            #expect(value >= 0 - 1e-12 && value <= 1 + 1e-12)
            #expect(value >= previous - 1e-12)
            previous = value
        }

        let fallStart = start + 0.1
        animator.setTargets([0, 0, 0, 0, 0, 0], at: fallStart)
        previous = animator.level(of: 0, at: fallStart)
        for step in 0...220 {
            let value = animator.level(of: 0, at: fallStart + Double(step) / 1000)
            #expect(value >= 0 - 1e-12 && value <= 1 + 1e-12)
            #expect(value <= previous + 1e-12)
            previous = value
        }
    }

    @Test func incomingLevelsAreClampedAndBadInputReadsAsZero() {
        var animator = VisualiserAnimator()
        animator.setTargets([-1, 2, .nan, 0.5, 0.5, 0.5], at: start)
        #expect(animator.levels(at: start + rise) == [0, 1, 0, 0.5, 0.5, 0.5])

        var short = VisualiserAnimator()
        short.setTargets([1, 1, 1], at: start)
        #expect(short.levels(at: start + rise) == [1, 1, 1, 0, 0, 0])
    }

    @Test func sampledBeforeItsStartABarReadsItsFromLevel() {
        var animator = VisualiserAnimator()
        animator.setTargets([1, 0, 0, 0, 0, 0], at: start)
        animator.setTargets([0.5, 0, 0, 0, 0, 0], at: start + 1)
        #expect(animator.level(of: 0, at: start + 1 - 0.5) == animator.bars[0].from)
    }

    @Test func resetPutsEveryBarAtZeroWithoutAnimation() {
        var animator = VisualiserAnimator()
        animator.setTargets([1, 1, 1, 1, 1, 1], at: start)
        animator.reset()
        #expect(animator == VisualiserAnimator())
        #expect(animator.levels(at: start) == [0, 0, 0, 0, 0, 0])
        #expect(animator.isSettled(at: start))
    }
}

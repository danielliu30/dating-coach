"""Build gold-voice judge exemplars from synthetic_llm convos.

Each target is a hand-authored contract JSON written under
docs/annotation_rubric.md: scores are window-local means of per-message
receptions; prose cites `Message N ("quote")`, names levers as open
questions, and never drafts, evaluates the match, or claims causes.

Emits `data/judge_gold_v1.jsonl` in the judge_train row shape
(conversation_id, input, target, user_id) so it can mix into any
judge SFT corpus.
"""

import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent.parent))

from app.config import get_settings
from app.schemas import AnalyzeRequest, Message
from app.scoring.base import chunk
from app.scoring.judge import judge_transcript

# conversation_id -> {"segments": {window_index: (score, comment)},
#                     "overall": {...}}
GOLD = {
    "llm-00000": {
        "segments": {
            0: (0.0, "Messages 1-4 (\"I've been thinking a lot about us\" through \"How was your weekend?\") all drew silence — four openers with no reply before the next one landed."),
            1: (0.4, "The photography share and coffee invite eventually drew Message 11 (\"Thanks! I loved the show\") — but only after Messages 6 and 8 went unanswered."),
            2: (0.72, "Message 9's brunch invite drew a concrete yes (\"Sure, brunch sounds good\") — the one direct ask in the flood got answered."),
            3: (0.5, "Nothing of the customer's to review."),
        },
        "overall": {
            "engagement_score": 0.4,
            "summary": "Nine of your thirteen messages went out before the match's first reply. The reception, when it came, was warm but generic — the specific threads you opened mostly went unanswered.",
            "strengths": [
                "Message 9's direct brunch ask drew the only concrete commitment in the conversation (\"Sure, brunch sounds good\").",
            ],
            "improvements": [
                "Four consecutive openers before any reply is a lot of threads to hold — what would change if each message waited for the last one to land?",
                "The match answered your plans but never your questions (\"book or trail recommendations\", \"How was your weekend?\") — what might a single specific question do that four broad ones didn't?",
            ],
            "reflection_questions": [
                "Setting their replies aside: did sending message after message into silence feel like investment, or like bracing?",
                "What were you hoping the flood of ideas would show them — and is there a version of that that fits in one message?",
            ],
            "patterns": [
                "Ten consecutive messages before the first reply; enthusiasm stayed constant as replies stayed absent.",
            ],
            "probes": [
                {"kind": "pattern-probe", "text": "What were you feeling in the stretch between message 4 and their first reply?", "anchor_positions": [0, 9]},
                {"kind": "want-check", "text": "Did this exchange feel like it was moving toward the kind of conversation you actually want?", "anchor_positions": []},
            ],
            "goal_scores": [],
        },
    },
    "llm-00093": {
        "segments": {
            0: (0.72, "Message 1's hiking-and-comics opener drew an engaged reply with a question back; Message 3's own question got a real, playful answer."),
            1: (0.85, "Both messages landed warm: Message 5's self-aware honesty drew \"You're funny\" plus a DC counter-offer; Message 7's movie-debate invite drew \"Works for me. When's a good time for you?\""),
            2: (0.92, "Message 11's enthusiasm drew a direct forward move — \"Swapping contact?\" — the strongest reception in the conversation."),
            3: (0.6, "Message 13's \"Definitely.\" drew a warm close (\"Can't wait to see you\")."),
        },
        "overall": {
            "engagement_score": 0.77,
            "summary": "Your messages landed throughout: every stretch drew questions back, and by the end the match was the one making forward moves — the contact swap came from them.",
            "strengths": [
                "Message 5 (\"I'm not good at taking compliments. I'll take that as a compliment\") — honest and light at once; it drew \"You're funny.\"",
                "Message 7 turned a shared interest into a concrete plan, and they answered with a time question, not a maybe.",
            ],
            "improvements": [
                "Message 9 left the plan floating (\"I'll text you when the weather's good\") — what would a concrete day have asked for that a vague one didn't?",
            ],
            "reflection_questions": [
                "Did this feel like the kind of momentum you want to build on — and what of it did you create?",
            ],
            "patterns": [
                "Every question you asked got a question back — the exchange stayed two-sided the whole way.",
            ],
            "probes": [
                {"kind": "feeling-surface", "text": "Setting the outcome aside: did you enjoy this conversation while it was happening?", "anchor_positions": []},
            ],
            "goal_scores": [],
        },
    },
    "llm-00185": {
        "segments": {
            0: (0.59, "Four heavy disclosures with no reply between them — the match's eventual answer (Message 7: \"I appreciate you being so open\") was warm but addressed the pile, not any single message."),
            1: (0.85, "Message 6's apology drew direct reassurance (\"No, it's not too much at all\"); Message 5's reading share drew an engaged question back."),
            2: (0.85, "The Frankl exchange was mutual — they had read it too and said it resonated. Real engagement, both directions."),
            3: (0.72, "Message 14's hike invite drew \"Sounds good to me! Let's plan a hike\" — a soft yes. Message 15's artifact-text drew nothing."),
        },
        "overall": {
            "engagement_score": 0.75,
            "summary": "The reception was genuinely warm once it arrived — but five messages of disclosure and apology went out before the match said anything at all.",
            "strengths": [
                "Message 9's specific book (\"Man's Search for Meaning\") gave them something concrete to meet — they shared they'd read it too.",
                "Message 14 converted the connection into a plan and got an immediate yes.",
            ],
            "improvements": [
                "Job loss, a new city, and a career rethink all landed in the first window — what would you want to learn about them before deciding how much of this belongs at the start?",
                "You apologized twice before they'd said a word (\"it's a lot to share\", \"Sorry if this is too much\") — what were you checking for, and could a question have asked it directly?",
            ],
            "reflection_questions": [
                "Did sharing this much this early feel like relief, or like a test you were bracing for them to pass?",
            ],
            "patterns": [
                "Apologizing-for-sharing recurs — Messages 3, 6, and 14 all checked whether the disclosure was too much.",
            ],
            "probes": [
                {"kind": "pattern-probe", "text": "What were you looking for when you asked to be \"seen for who I am\" — and did their reply give it?", "anchor_positions": [3, 5]},
                {"kind": "feeling-surface", "text": "Did you enjoy this conversation, or mostly manage it?", "anchor_positions": []},
            ],
            "goal_scores": [],
        },
    },
    "llm-00302": {
        "segments": {
            0: (0.15, "Four messages, three unanswered — only the book club thread drew a reply (Message 6: \"the book club sounds fun\")."),
            1: (0.6, "Message 7's concrete ask (\"Saturday at 10\") drew a concrete yes — but it sits between two more apologies for texting volume."),
            2: (0.62, "Message 11's thanks-for-not-being-annoyed drew real reassurance (\"I'm just happy to be part of the plan\")."),
            3: (0.6, "The excitement notes drew a warm close (\"Agreed. See you Saturday!\")."),
        },
        "overall": {
            "engagement_score": 0.49,
            "summary": "The plan landed — but you narrated your own worry about messaging too much four separate times, and the match spent more replies reassuring you than building anything new.",
            "strengths": [
                "Message 7 asked for a specific thing (\"this Saturday at 10\") and got a specific yes — directness worked here.",
            ],
            "improvements": [
                "Three apologies for message volume did more to name the anxiety than to relieve it — what would letting one message stand without commentary have risked?",
                "Several messages restated the same enthusiasm (\"Just excited\", \"So excited\", \"Can't wait\") — what could one of those slots have asked about them instead?",
            ],
            "reflection_questions": [
                "What did the apologizing protect you from — and did their patience feel earned or lucky?",
            ],
            "patterns": [
                "Four separate apologies or self-references for texting frequency (Messages 3, 5, 8, 11).",
            ],
            "probes": [
                {"kind": "pattern-probe", "text": "Four times you named that you were talking a lot — what was each apology asking for?", "anchor_positions": [3, 5, 8, 11]},
            ],
            "goal_scores": [],
        },
    },
    "syn-00004": {
        "segments": {
            0: (0.4, "The nostalgia opener drew a playful correction (\"I didn't call you that\") — but the beer IOU and the follow-up went unanswered inside the window."),
            1: (0.72, "Message 5's honest \"I miss you, honestly\" got a real answer — \"You miss us... But we're still friends, right?\" — and Message 7's directness drew a direct question back."),
            2: (0.77, "The hardest window went best: \"I want to know if you still feel the same\" drew \"I do. But I also know it's complicated\" — honest met with honest."),
            3: (0.72, "Message 16's brewery suggestion drew \"Definitely. I'm looking forward to it\" — a soft commitment to keep showing up."),
            4: (0.5, "Nothing of the customer's to review."),
        },
        "overall": {
            "engagement_score": 0.62,
            "summary": "You said the hard things plainly — that you miss them, that you want more than friends — and every direct statement drew a direct answer. Their answers were warm and bounded at once.",
            "strengths": [
                "Message 9 named what you wanted instead of hinting (\"I want more than just friends\") — it drew their most substantive reply.",
                "Message 12 asked for thinking, not a decision — pressure stayed low and they agreed to exactly that.",
            ],
            "improvements": [
                "Message 4's nostalgia led before Message 5's honesty — what would opening with the feeling have changed about the first exchange?",
            ],
            "reflection_questions": [
                "They said \"I do\" and \"it's complicated\" in the same breath — which half were you listening to?",
                "If the answer stays \"just friends,\" does the brewery plan still feel like a good idea?",
            ],
            "patterns": [
                "Rekindling framed through shared history — hikes, adventures, \"new memories\" — recurs as the argument for more.",
            ],
            "probes": [
                {"kind": "want-check", "text": "What would \"seeing where this could go\" actually look like to you — and did this conversation move toward it?", "anchor_positions": [7, 10]},
                {"kind": "feeling-surface", "text": "Did asking plainly feel better or worse than the hinting would have?", "anchor_positions": [9]},
            ],
            "goal_scores": [],
        },
    },
    "syn-00098": {
        "segments": {
            0: (0.15, "Four consecutive openers; only the fourth — the trail ask — drew anything (\"Hey, sounds cool\")."),
            1: (0.33, "The directions and enthusiasm drew \"Sure, that sounds nice. Saturday it is\" — but Message 7's stacked after-hike plans went unanswered."),
            2: (0.6, "The meetup details landed: \"Will do. Can't wait!\" — logistics, not conversation, carried this stretch."),
            3: (0.4, "Two more check-ins drew the same short confirmation (\"Yeah, I'm still in\") — reception thinning."),
            4: (0.6, "Morning-of messages drew \"Good morning! Still on it\" — the last real reply they sent."),
            5: (0.2, "Message 21's \"Me neither. I'm already heading out\" is the last you heard; your next three went silent."),
            6: (0.0, "Three unanswered messages ending in \"Can you text back when you're ready?\" — silence is the data here."),
        },
        "overall": {
            "engagement_score": 0.33,
            "summary": "The plan was confirmed three separate times — and they didn't show. Your messages kept arriving at a steady clip while their replies thinned from engaged to polite to none.",
            "strengths": [
                "Messages 10 and 25 named concrete logistics (time, place, shoes) — the parts of the conversation that actually got done.",
            ],
            "improvements": [
                "By Message 17 you were checking in hourly without new content — what would one message saying less have made room for?",
                "Messages 25-27 checked on them three ways after the trail went quiet — at what point does the checking itself become the message?",
            ],
            "reflection_questions": [
                "Where did you first feel the balance tip — before or after you'd arrived?",
            ],
            "patterns": [
                "Repeated confirmation-seeking: the hike was re-asked or re-confirmed at Messages 4, 14, 15, 18, 20, and 24.",
                "Your message rate held constant as their reply length shrank — energy stayed high on one side only.",
            ],
            "probes": [
                {"kind": "pattern-probe", "text": "Six messages re-confirming the plan — what did each new confirmation change?", "anchor_positions": [4, 14, 15, 18, 20, 24]},
                {"kind": "feeling-surface", "text": "Did you enjoy this exchange, or were you maintaining it?", "anchor_positions": []},
            ],
            "goal_scores": [],
        },
    },
    "syn-00225": {
        "segments": {
            0: (0.21, "Three disclosures and a permission-check went unanswered before the theater mention landed — \"That sounds like an interesting journey.\""),
            1: (0.85, "The escape hatch worked: Message 6's question (\"Have you ever performed in public?\") drew their open mic share; Message 8's band question got Bon Iver and Fleet Foxes."),
            2: (0.3, "The show invite went unanswered; the relocation question — a big ask for message 11 — drew a guarded real reply (\"Not really, I like my current city\")."),
            3: (0.6, "The close drew \"Let's keep talking and see where it takes us\" — open but noncommittal."),
        },
        "overall": {
            "engagement_score": 0.49,
            "summary": "When you asked about them — performing, bands — the exchange woke up. When you front-loaded biography and future-moves questions, it went quiet.",
            "strengths": [
                "Message 6's direct question (\"Have you ever performed in public?\") unlocked the conversation's best stretch — shared interest, both directions.",
            ],
            "improvements": [
                "Message 11's relocation question arrived before a first meeting — what would make that worth asking now, versus after you'd shared a room?",
                "Your opener announced a \"game\" and a breakup before hello — what would you want them to know first about who you are now?",
            ],
            "reflection_questions": [
                "Did the autobiography feel necessary for them to know, or necessary for you to say?",
            ],
            "patterns": [
                "Big-frame questions (history, relocation, life direction) alternate with light ones — the light ones land better.",
            ],
            "probes": [
                {"kind": "pattern-probe", "text": "What were you hoping the early history-dump would buy — and did the replies after it differ from the ones before?", "anchor_positions": [1, 2, 3]},
            ],
            "goal_scores": [],
        },
    },
    "syn-00318": {
        "segments": {
            0: (0.28, "Three messages before the first reply — the band-shirt callback drew nothing, but Message 3's thinking-of-you note landed (\"You're a guitar player? That's awesome!\")."),
            1: (0.85, "The jazz fest ask drew a counter-offer, not a dodge — \"How about the one after?\" — and the confirm got \"I'll be there!\""),
            2: (0.5, "Message 9's confirmation is the last word; no reply yet recorded."),
        },
        "overall": {
            "engagement_score": 0.56,
            "summary": "Slow ignition, strong close: your early messages chased attention with emoji and callbacks, but the concrete plan ask landed cleanly — they counter-proposed rather than deflected.",
            "strengths": [
                "Message 5 was a real invitation with a specific event — it got a specific answer instead of a vague maybe.",
            ],
            "improvements": [
                "The first three messages reached for attention three different ways — what would a single message with the show invite have done that the teaser run didn't?",
            ],
            "reflection_questions": [
                "Did it feel like they were slow to engage, or like your first messages gave them nothing to answer?",
            ],
            "patterns": [
                "Emoji-forward energy front-loaded; it thinned once a real plan was on the table.",
            ],
            "probes": [
                {"kind": "want-check", "text": "Did the counter-offer (\"how about the one after?\") read as interest to you — because on the observable evidence, it was.", "anchor_positions": [5]},
            ],
            "goal_scores": [],
        },
    },
    "syn-00484": {
        "segments": {
            0: (0.6, "The nostalgia opener drew a warm \"I miss those hikes\" — but the worry underneath it (\"Is that true?\") was already in the window."),
            1: (0.5, "The direct asks got deflected, not answered: \"You never talk about your work stuff\" drew \"personal stuff\"; \"keeping me at arm's length\" drew \"let's keep it light.\""),
            2: (0.38, "Message 10's honest fear (\"What if I'm the one making you tired?\") drew \"I just... need space\"; Message 12's \"Space? Like a ghost?\" drew an ellipsis and then nothing."),
            3: (0.5, "Nothing of the customer's to review."),
        },
        "overall": {
            "engagement_score": 0.5,
            "summary": "You asked direct questions about distance and got honest thinning in reply — every probe pushed for reassurance the match wasn't offering.",
            "strengths": [
                "Message 10 named the fear directly instead of spiraling around it — it drew their most honest sentence (\"I just... need space\").",
            ],
            "improvements": [
                "Each of their deflections was met with a harder question (\"Busy? Or just me\", \"Let's be real\") — what were you hoping pressure would produce that patience wouldn't?",
            ],
            "reflection_questions": [
                "When they said \"space,\" what did you hear — and did asking again change the answer or just the wording?",
            ],
            "patterns": [
                "Every vague reply was treated as an opening to press further — reassurance-seeking recurred across Messages 2, 4, 6, 8, 10, 12.",
            ],
            "probes": [
                {"kind": "pattern-probe", "text": "What were you asking for underneath \"is that true?\" — and could any answer have provided it?", "anchor_positions": [1, 7, 9, 11]},
            ],
            "goal_scores": [],
        },
    },
    "syn-00576": {
        "segments": {
            0: (0.4, "Four unanswered re-openers — the apology, the compliment, and the catch-up all drew the same late \"I've been really busy.\""),
            1: (0.3, "Message 6's schedule question went unanswered; the art exhibit pivot drew a lukewarm \"It was pretty cool.\""),
            2: (0.5, "Message 11's coffee ask is the bright spot — \"Sure, sounds good. What day?\" — a real yes, briefly."),
            3: (0.3, "The Friday confirmation drew \"Okay, that works\" — and then your last two messages drew silence."),
        },
        "overall": {
            "engagement_score": 0.38,
            "summary": "Reception stayed thin from return to close: the plan got a yes, but enthusiasm on your side never got more than politeness back.",
            "strengths": [
                "Message 11 was direct and low-pressure (\"Want to catch up over coffee soon?\") — it drew the only forward-looking reply.",
            ],
            "improvements": [
                "Four messages reopened the conversation before they'd answered one — what would a single clean re-entry have risked?",
                "After \"Busy week, sorry\" the next message was a plan ask — what might acknowledging their bandwidth have opened that pushing past it didn't?",
            ],
            "reflection_questions": [
                "Did returning feel like reconnecting, or like pitching to someone halfway out the door?",
            ],
            "patterns": [
                "Each silence was answered with more messages — volume substituted for reply throughout.",
            ],
            "probes": [
                {"kind": "pattern-probe", "text": "What did the four-message return say that one message couldn't?", "anchor_positions": [0, 1, 2, 3]},
            ],
            "goal_scores": [],
        },
    },
    "syn-00793": {
        "segments": {
            0: (0.62, "The shirt callback went unanswered, but Message 2's direct ask (\"Wanna grab coffee?\") drew \"Yeah, sure! When?\" — the fastest possible reception."),
            1: (0.72, "Logistics closed cleanly: \"3 works for me\" drew a playful reply, and your \"See you then\" drew \"Can't wait!\""),
            2: (0.5, "Nothing of the customer's to review."),
        },
        "overall": {
            "engagement_score": 0.66,
            "summary": "Two messages did all the work: a direct invite and a concrete time. The rest was smooth, mutual closing.",
            "strengths": [
                "Message 2 skipped preamble — \"Wanna grab coffee?\" — and was answered in kind.",
            ],
            "improvements": [
                "The shirt reference went unanswered — specific to them, but it didn't ask for anything; what could the same observation have asked instead?",
            ],
            "reflection_questions": [
                "Did the ease here feel like chemistry, or like low stakes — and is there a difference you care about?",
            ],
            "patterns": [],
            "probes": [
                {"kind": "feeling-surface", "text": "Did the ease here feel like chemistry, like low stakes, or like something else?", "anchor_positions": []},
            ],
            "goal_scores": [],
        },
    },
    "syn-00884": {
        "segments": {
            0: (0.21, "Four rapid-fire questions; the hiking one landed (\"I love hiking!\"), the other three went unanswered."),
            1: (0.48, "The tips offer drew \"Any recommendations?\" — but your actual recommendation went unanswered while they pivoted to your cooking question."),
            2: (0.85, "The cook-together suggestion drew \"Sounds like fun. Do you have any specific recipes in mind?\" — engaged and curious."),
            3: (0.85, "The goals question landed big: they shared marriage-and-kids and asked back (\"What about you?\")."),
            4: (0.6, "Mutual vision talk stayed real (\"I want to be settled and have a family\") — engaged but starting to sound like an interview checklist."),
            5: (0.85, "\"Maybe we can start planning some of these steps together?\" drew \"Sounds like a plan. Looking forward to it!\""),
        },
        "overall": {
            "engagement_score": 0.64,
            "summary": "Once the question spray settled into topics, everything landed — cooking, life goals, even joint-planning talk. But conversation two questions deep is still two questions deep.",
            "strengths": [
                "Message 11's cook-together pivot turned a topic into a shared plan — it drew curiosity back, not just agreement.",
            ],
            "improvements": [
                "Four questions in one window meant three went unanswered — which of them did you actually want the answer to?",
                "Messages 15-21 march through marriage, kids, and planning like a compatibility form — what would you have learned by asking one of those well, later?",
            ],
            "reflection_questions": [
                "Did the future-talk feel like connection forming, or like two checklists comparing notes?",
            ],
            "patterns": [
                "Multi-question bursts early taper to one-at-a-time as the conversation warms — the single questions are the ones that land.",
            ],
            "probes": [
                {"kind": "pattern-probe", "text": "You asked four questions before they'd answered one — what was the spray for?", "anchor_positions": [0, 1, 2, 3]},
                {"kind": "want-check", "text": "Is \"planning steps together\" at message 21 moving toward what you want, or just moving?", "anchor_positions": [20, 21]},
            ],
            "goal_scores": [],
        },
    },
}

CONV_SOURCE = Path(__file__).resolve().parent.parent / "data" / "synthetic_llm.jsonl"
OUT = Path(__file__).resolve().parent.parent / "data" / "judge_gold_v1.jsonl"


def main() -> None:
    settings = get_settings()
    rows = {json.loads(l)["conversation_id"]: json.loads(l)
            for l in CONV_SOURCE.read_text().splitlines() if l.strip()}
    out = []
    for cid, gold in GOLD.items():
        convo = rows[cid]
        messages = [Message(position=m["position"], sender=m["sender"],
                            body=m["body"], sent_at=m.get("sent_at"))
                    for m in convo["messages"]]
        boundaries = [(s, e) for s, e, _ in chunk(messages, settings.segment_size)]
        request = AnalyzeRequest(conversation_id=cid, messages=messages)
        segments = []
        for i, (s, e) in enumerate(boundaries):
            score, comment = gold["segments"][i]
            segments.append({"start_position": s, "end_position": e,
                             "engagement_score": score, "comment": comment})
        target = json.dumps({"segments": segments, "overall": gold["overall"]},
                            ensure_ascii=False)
        out.append(json.dumps({
            "conversation_id": cid,
            "input": judge_transcript(request, boundaries),
            "target": target,
            "user_id": "gold-v1",
        }, ensure_ascii=False))
    OUT.write_text("\n".join(out) + "\n")
    print(f"{OUT}: {len(out)} gold exemplars")


if __name__ == "__main__":
    main()

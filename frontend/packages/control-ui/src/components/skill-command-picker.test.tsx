// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { SkillCommandPicker } from "./skill-command-picker";

afterEach(cleanup);

const catalog = {
	skills: [{ id: "brainstorming", name: "Brainstorming", description: "先发散" }],
	commands: [{ name: "review", description: "审查改动" }],
};

describe("SkillCommandPicker", () => {
	it("一级先显示「命令」入口与技能", () => {
		render(
			<SkillCommandPicker
				catalog={catalog}
				onPickCommand={() => undefined}
				onPickSkill={() => undefined}
			/>,
		);
		fireEvent.click(screen.getByLabelText("选择技能或命令"));
		expect(screen.getByText("命令")).toBeTruthy();
		expect(screen.getByText("@brainstorming")).toBeTruthy();
	});

	it("点「命令」进入二级并回调选中的命令", () => {
		const onPickCommand = vi.fn();
		render(
			<SkillCommandPicker
				catalog={{ skills: [], commands: [{ name: "review", description: "r" }] }}
				onPickCommand={onPickCommand}
				onPickSkill={() => undefined}
			/>,
		);
		fireEvent.click(screen.getByLabelText("选择技能或命令"));
		fireEvent.click(screen.getByText("命令"));
		fireEvent.click(screen.getByText("/review"));
		expect(onPickCommand).toHaveBeenCalledWith("review");
	});

	it("点技能直接回调", () => {
		const onPickSkill = vi.fn();
		render(
			<SkillCommandPicker
				catalog={catalog}
				onPickCommand={() => undefined}
				onPickSkill={onPickSkill}
			/>,
		);
		fireEvent.click(screen.getByLabelText("选择技能或命令"));
		fireEvent.click(screen.getByText("@brainstorming"));
		expect(onPickSkill).toHaveBeenCalledWith("brainstorming");
	});

	it("没有技能也没有命令时不显示按钮", () => {
		const { container } = render(
			<SkillCommandPicker
				catalog={{ skills: [], commands: [] }}
				onPickCommand={() => undefined}
				onPickSkill={() => undefined}
			/>,
		);
		expect(container.querySelector("button")).toBeNull();
	});
});

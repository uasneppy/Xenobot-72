package claude

import (
	"encoding/json"
	"slices"
	"strings"
)

// Web search is Anthropic's server-side tool: the API runs the searches inside the one request. The
// basic version is used, so there is no dynamic filtering and no code execution in the answer.
// https://platform.claude.com/docs/en/agents-and-tools/tool-use/web-search-tool

const (
	webSearchType = "web_search_20250305"
	webSearchName = "web_search"
	// maxResumes bounds how often a paused turn (stop_reason pause_turn) is sent back to continue.
	maxResumes = 2
	// maxSources bounds the citations one reply reports.
	maxSources = 10

	blockText         = "text"
	blockServerTool   = "server_tool_use"
	blockSearchResult = "web_search_tool_result"
)

// webSearchTool is the tool's definition. The API counts max_uses over the whole turn, resumes included.
type webSearchTool struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	MaxUses int    `json:"max_uses"`
}

// Source is one page the answer cites, as the API reports it. Neither value is checked here.
type Source struct {
	URL   string
	Title string
}

type contentOut struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Content   json.RawMessage `json:"content"`
	Citations []struct {
		Type  string `json:"type"`
		URL   string `json:"url"`
		Title string `json:"title"`
	} `json:"citations"`
}

// searchOf reads what the searches did: how many result blocks were errors, how many were results, the
// index of the last block of the search itself (-1 when there is none) and the pages the text after it
// cites.
func searchOf(blocks []contentOut) (failed, succeeded, last int, sources []Source) {
	last = -1
	for i, block := range blocks {
		if block.Type != blockServerTool && block.Type != blockSearchResult {
			continue
		}
		last = i
		if block.Type == blockSearchResult {
			// A success is a list of results; an error is one object.
			if strings.HasPrefix(strings.TrimSpace(string(block.Content)), "[") {
				succeeded++
			} else {
				failed++
			}
		}
	}
	if succeeded == 0 {
		return failed, succeeded, last, nil
	}
	for _, block := range blocks[last+1:] {
		for _, c := range block.Citations {
			if block.Type != blockText || c.Type != "web_search_result_location" || len(sources) >= maxSources ||
				slices.ContainsFunc(sources, func(s Source) bool { return s.URL == c.URL }) {
				continue
			}
			sources = append(sources, Source{URL: c.URL, Title: c.Title})
		}
	}
	return failed, succeeded, last, sources
}

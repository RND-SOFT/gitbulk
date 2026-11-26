# frozen_string_literal: true

require 'logger'
require 'active_support'
require_relative 'gitbulk/version'
require_relative 'gitbulk/utils'

module Gitbulk
  class Error < StandardError; end
end


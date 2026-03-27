require 'logger'
require 'colorize'
require 'open3'
require 'active_support/all'

module Gitbulk
  class Util

    class << self

      def logger
        $logger ||= ActiveSupport::TaggedLogging.new(Logger.new(STDOUT)).tap do |logger|
          logger.level = ENV.fetch('LOG_LEVEL', Logger::INFO)
          formatter = Logger::Formatter.new
          formatter.extend ActiveSupport::TaggedLogging::Formatter
          logger.formatter = formatter
        end
      end

      def setup
        STDOUT.sync = true
        STDERR.sync = true

        String.class_eval do
          def to_bool
            return true   if self == true   || self =~ (/(true|t|yes|y|1)$/i)
            return false  if self == false  || self.blank? || self =~ (/(false|f|no|n|0)$/i)

            raise ArgumentError.new("invalid value for Boolean: \"#{self}\"")
          end
        end
      end

      def within_repo(git, logger: $logger)
        _host, name = git.split(':')

        logger.tagged(name) do
          if File.exist?(name)
            Dir.chdir(name) do |_dir|
              cmd!('git fetch --prune', logger: logger)
              yield(name)
            end
          else
            cmd!("git clone --mirror #{git} #{name}", logger: logger)
            Dir.chdir(name) do |_dir|
              yield(name)
            end
          end
        end
      end

      def name_slug(git)
        git.downcase.gsub(/\W+/, '_')
      end

      def cmd!(cmd, capture: false, logger: $logger)
        $cmdnum ||= 0
        $cmdnum += 1
        tag = $cmdnum.to_s.rjust(3, '0')
        output = ''

        logger.tagged("CMD#{tag}".colorize(:light_black)) do
          logger.debug cmd.colorize(:light_black)
        end

        code = Open3.popen3(cmd) do |stdin, stdout, stderr, thr|
          stdin.close_write
          files = [stdout, stderr]

          until files.empty?
            ready = IO.select(files)
            readable = ready[0]

            readable.each do |f|
              begin
                line = f.readline
                if f == stderr
                  logger.tagged("ERR#{tag}") { logger.error(line.strip) }
                else
                  output += line
                  logger.tagged("OUT#{tag}") { logger.info(line.strip) } unless capture
                end
              rescue EOFError => e
                files.delete f
              end
            end
          end

          thr.value
        end

        raise "Execution failed #{code}: #{cmd}" unless code.success?

        output
      end


    end

  end
end

